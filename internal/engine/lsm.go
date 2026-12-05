package engine

import (
	"bytes"
	"errors"
	"io"
	"sync"

	"github.com/cockroachdb/pebble"
	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
)

type bufferedTx struct {
	read    func([]byte) ([]byte, error)
	pending map[string][]byte
	set     func([]byte, []byte) error
	remove  func([]byte) error
}

func (t bufferedTx) get(key []byte) ([]byte, error) {
	if value, ok := t.pending[string(key)]; ok {
		if value == nil {
			return nil, ErrMissing
		}
		return value, nil
	}
	return t.read(key)
}
func (t bufferedTx) put(key, value []byte) error {
	t.pending[string(key)] = value
	return t.set(key, value)
}
func (t bufferedTx) del(key []byte) error {
	t.pending[string(key)] = nil
	return t.remove(key)
}

type quietLogger struct{}

func (quietLogger) Infof(string, ...interface{}) {}
func (quietLogger) Fatalf(format string, args ...interface{}) {
	pebble.DefaultLogger.Fatalf(format, args...)
}

func openPebble(dir string) (Store, string, error) {
	db, err := pebble.Open(dir, &pebble.Options{Logger: quietLogger{}})
	if err != nil {
		return nil, "", err
	}
	get := func(key []byte) ([]byte, error) {
		value, closer, err := db.Get(key)
		if errors.Is(err, pebble.ErrNotFound) {
			return nil, ErrMissing
		}
		if err != nil {
			return nil, err
		}
		return bytes.Clone(value), closer.Close()
	}
	var writers sync.Mutex
	view := func(fn func(kvTx) error) error { return fn(bufferedTx{read: get}) }
	write := func(fn func(kvTx) error) (err error) {
		writers.Lock()
		defer writers.Unlock()
		batch := db.NewBatch()
		defer func() { err = errors.Join(err, batch.Close()) }()
		tx := bufferedTx{get, make(map[string][]byte),
			func(k, v []byte) error { return batch.Set(k, v, nil) },
			func(k []byte) error { return batch.Delete(k, nil) }}
		if err := fn(tx); err != nil {
			return err
		}
		return batch.Commit(pebble.Sync)
	}
	scan := func(from []byte, limit int) (rows []Record, err error) {
		it, err := db.NewIter(nil)
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, it.Close()) }()
		rows = make([]Record, 0, limit)
		for ok := it.SeekGE(from); ok && len(rows) < limit; ok = it.Next() {
			value, err := it.ValueAndErr()
			if err != nil {
				return nil, err
			}
			rows = appendRecord(rows, it.Key(), value)
		}
		return rows, it.Error()
	}
	return &kvStore{view, write, scan, db.Close}, "", nil
}

func openLevel(dir string) (Store, string, error) {
	db, err := leveldb.OpenFile(dir, nil)
	if err != nil {
		return nil, "", err
	}
	get := func(key []byte) ([]byte, error) {
		value, err := db.Get(key, nil)
		if errors.Is(err, leveldb.ErrNotFound) {
			return nil, ErrMissing
		}
		return value, err
	}
	var writers sync.Mutex
	view := func(fn func(kvTx) error) error { return fn(bufferedTx{read: get}) }
	write := func(fn func(kvTx) error) error {
		writers.Lock()
		defer writers.Unlock()
		batch := new(leveldb.Batch)
		tx := bufferedTx{get, make(map[string][]byte),
			func(k, v []byte) error { batch.Put(k, v); return nil },
			func(k []byte) error { batch.Delete(k); return nil }}
		if err := fn(tx); err != nil {
			return err
		}
		return db.Write(batch, &opt.WriteOptions{Sync: true})
	}
	scan := func(from []byte, limit int) ([]Record, error) {
		rows := make([]Record, 0, limit)
		it := db.NewIterator(nil, nil)
		defer it.Release()
		for ok := it.Seek(from); ok && len(rows) < limit; ok = it.Next() {
			rows = appendRecord(rows, it.Key(), it.Value())
		}
		return rows, it.Error()
	}
	return &kvStore{view, write, scan, db.Close}, "", nil
}

var _ io.Closer = (*kvStore)(nil)

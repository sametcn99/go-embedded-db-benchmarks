package engine

import (
	"errors"
	"fmt"

	"github.com/PowerDNS/lmdb-go/lmdb"
)

type lmdbTx struct {
	tx   *lmdb.Txn
	root lmdb.DBI
}

func (t lmdbTx) get(key []byte) ([]byte, error) {
	value, err := t.tx.Get(t.root, key)
	if lmdb.IsNotFound(err) {
		return nil, ErrMissing
	}
	return value, err
}
func (t lmdbTx) put(key, value []byte) error { return t.tx.Put(t.root, key, value, 0) }
func (t lmdbTx) del(key []byte) error        { return t.tx.Del(t.root, key, nil) }

func openLMDB(dir string) (Store, string, error) {
	env, err := lmdb.NewEnv()
	if err != nil {
		return nil, "", err
	}
	for _, setup := range []func() error{
		func() error { return env.SetMapSize(8 << 30) },
		func() error { return env.SetMaxReaders(512) },
		func() error { return env.Open(dir, 0, 0600) },
	} {
		if err := setup(); err != nil {
			return nil, "", errors.Join(err, env.Close())
		}
	}
	var root lmdb.DBI
	if err := env.View(func(tx *lmdb.Txn) error {
		var err error
		root, err = tx.OpenRoot(0)
		return err
	}); err != nil {
		return nil, "", errors.Join(err, env.Close())
	}

	view := func(fn func(kvTx) error) error {
		return env.View(func(tx *lmdb.Txn) error { return fn(lmdbTx{tx, root}) })
	}
	write := func(fn func(kvTx) error) error {
		return env.Update(func(tx *lmdb.Txn) error { return fn(lmdbTx{tx, root}) })
	}
	scan := func(from []byte, limit int) ([]Record, error) {
		rows := make([]Record, 0, limit)
		err := env.View(func(tx *lmdb.Txn) error {
			cursor, err := tx.OpenCursor(root)
			if err != nil {
				return err
			}
			defer cursor.Close()
			key, value, err := cursor.Get(from, nil, lmdb.SetRange)
			for err == nil && len(rows) < limit {
				rows = appendRecord(rows, key, value)
				if len(rows) == limit {
					break
				}
				key, value, err = cursor.Get(nil, nil, lmdb.Next)
			}
			if lmdb.IsNotFound(err) {
				return nil
			}
			return err
		})
		return rows, err
	}
	major, minor, patch, _ := lmdb.Version()
	return &kvStore{view, write, scan, env.Close}, fmt.Sprintf("%d.%d.%d", major, minor, patch), nil
}

package engine

import (
	"errors"

	"github.com/dgraph-io/badger/v4"
)

type badgerTx struct{ tx *badger.Txn }

func (t badgerTx) get(key []byte) ([]byte, error) {
	item, err := t.tx.Get(key)
	if errors.Is(err, badger.ErrKeyNotFound) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	return item.ValueCopy(nil)
}
func (t badgerTx) put(key, value []byte) error { return t.tx.Set(key, value) }
func (t badgerTx) del(key []byte) error        { return t.tx.Delete(key) }

func openBadger(dir string) (Store, string, error) {
	db, err := badger.Open(badger.DefaultOptions(dir).WithSyncWrites(true).WithLogger(nil))
	if err != nil {
		return nil, "", err
	}
	view := func(fn func(kvTx) error) error {
		return db.View(func(tx *badger.Txn) error { return fn(badgerTx{tx}) })
	}
	write := func(fn func(kvTx) error) error {
		return db.Update(func(tx *badger.Txn) error { return fn(badgerTx{tx}) })
	}
	scan := func(from []byte, limit int) ([]Record, error) {
		rows := make([]Record, 0, limit)
		err := db.View(func(tx *badger.Txn) error {
			it := tx.NewIterator(badger.DefaultIteratorOptions)
			defer it.Close()
			for it.Seek(from); it.Valid() && len(rows) < limit; it.Next() {
				item := it.Item()
				err := item.Value(func(value []byte) error {
					rows = appendRecord(rows, item.Key(), value)
					return nil
				})
				if err != nil {
					return err
				}
			}
			return nil
		})
		return rows, err
	}
	return &kvStore{view, write, scan, db.Close}, "", nil
}

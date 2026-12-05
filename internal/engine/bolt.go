package engine

import (
	"bytes"
	"errors"
	"path/filepath"

	bolt "go.etcd.io/bbolt"
)

type boltTx struct{ b *bolt.Bucket }

var bucketName = []byte("records")

func (t boltTx) get(key []byte) ([]byte, error) {
	value := t.b.Get(key)
	if value == nil {
		return nil, ErrMissing
	}
	return bytes.Clone(value), nil
}

func (t boltTx) put(key, value []byte) error { return t.b.Put(key, value) }
func (t boltTx) del(key []byte) error        { return t.b.Delete(key) }

func openBolt(dir string) (Store, string, error) {
	db, err := bolt.Open(filepath.Join(dir, "data.bolt"), 0600, nil)
	if err != nil {
		return nil, "", err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bucketName)
		return err
	})
	if err != nil {
		return nil, "", errors.Join(err, db.Close())
	}
	view := func(fn func(kvTx) error) error {
		return db.View(func(tx *bolt.Tx) error { return fn(boltTx{tx.Bucket(bucketName)}) })
	}
	write := func(fn func(kvTx) error) error {
		return db.Update(func(tx *bolt.Tx) error { return fn(boltTx{tx.Bucket(bucketName)}) })
	}
	scan := func(from []byte, limit int) ([]Record, error) {
		rows := make([]Record, 0, limit)
		err := db.View(func(tx *bolt.Tx) error {
			cursor := tx.Bucket(bucketName).Cursor()
			for key, value := cursor.Seek(from); key != nil && len(rows) < limit; key, value = cursor.Next() {
				rows = appendRecord(rows, key, value)
			}
			return nil
		})
		return rows, err
	}
	return &kvStore{view, write, scan, db.Close}, "", nil
}

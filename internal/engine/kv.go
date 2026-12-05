package engine

import (
	"bytes"
	"context"
	"encoding/binary"
)

type kvTx interface {
	get([]byte) ([]byte, error)
	put([]byte, []byte) error
	del([]byte) error
}

type kvStore struct {
	view      func(func(kvTx) error) error
	write     func(func(kvTx) error) error
	rangeFrom func([]byte, int) ([]Record, error)
	close     func() error
}

func keyBytes(key uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, key)
}

// appendRecord owns values after cursors and transactions release their buffers.
func appendRecord(rows []Record, key, value []byte) []Record {
	return append(rows, Record{binary.BigEndian.Uint64(key), bytes.Clone(value)})
}

func (s *kvStore) Get(ctx context.Context, key uint64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var value []byte
	err := s.view(func(tx kvTx) error {
		var err error
		value, err = tx.get(keyBytes(key))
		return err
	})
	return value, err
}

func (s *kvStore) Insert(ctx context.Context, rows []Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.write(func(tx kvTx) error {
		for _, row := range rows {
			key := keyBytes(row.Key)
			if _, err := tx.get(key); err == nil {
				return ErrExists
			} else if err != ErrMissing {
				return err
			}
			if err := tx.put(key, row.Value); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *kvStore) Update(ctx context.Context, row Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.write(func(tx kvTx) error {
		key := keyBytes(row.Key)
		if _, err := tx.get(key); err != nil {
			return err
		}
		return tx.put(key, row.Value)
	})
}

func (s *kvStore) Delete(ctx context.Context, id uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.write(func(tx kvTx) error {
		key := keyBytes(id)
		if _, err := tx.get(key); err != nil {
			return err
		}
		return tx.del(key)
	})
}

func (s *kvStore) Scan(ctx context.Context, from uint64, limit int) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return []Record{}, nil
	}
	return s.rangeFrom(keyBytes(from), limit)
}

func (s *kvStore) Close() error { return s.close() }

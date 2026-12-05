package engine

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestAdapters(t *testing.T) {
	for _, adapter := range All {
		t.Run(adapter.ID, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			db, version, err := adapter.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if db != nil {
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				}
			})
			if adapter.Describe(version).Version == "" {
				t.Fatal("missing version")
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			wantError := func(err, expected error) {
				t.Helper()
				if !errors.Is(err, expected) {
					t.Fatalf("got %v, want %v", err, expected)
				}
			}
			wantValue := func(key uint64, expected string) {
				t.Helper()
				value, err := db.Get(ctx, key)
				must(err)
				if !bytes.Equal(value, []byte(expected)) {
					t.Fatalf("%d: got %q, want %q", key, value, expected)
				}
			}
			must(db.Insert(ctx, []Record{{256, []byte("first")}, {1, []byte("one")}, {65536, []byte("last")}}))
			must(db.Update(ctx, Record{256, []byte("updated")}))
			wantValue(256, "updated")
			wantError(db.Insert(ctx, []Record{{20, []byte("rollback")}, {256, []byte("duplicate")}}), ErrExists)
			wantError(db.Insert(ctx, []Record{{30, []byte("one")}, {30, []byte("two")}}), ErrExists)
			for _, key := range []uint64{20, 30} {
				_, err := db.Get(ctx, key)
				wantError(err, ErrMissing)
			}
			wantError(db.Update(ctx, Record{42, []byte("missing")}), ErrMissing)
			wantError(db.Delete(ctx, 42), ErrMissing)
			must(db.Delete(ctx, 1))
			_, err = db.Get(ctx, 1)
			wantError(err, ErrMissing)
			rows, err := db.Scan(ctx, 2, 2)
			must(err)
			if len(rows) != 2 || rows[0].Key != 256 || rows[1].Key != 65536 {
				t.Fatalf("unexpected scan results %+v", rows)
			}
			must(db.Close())
			db = nil
			db, _, err = adapter.Open(dir)
			must(err)
			wantValue(256, "updated")
			wantValue(65536, "last")
			_, err = db.Get(ctx, 1)
			wantError(err, ErrMissing)
		})
	}
}

// Package engine defines the storage contract shared by all workloads.
package engine

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
)

var (
	ErrMissing = errors.New("key does not exist")
	ErrExists  = errors.New("key already exists")
)

type Record struct {
	Key   uint64
	Value []byte
}

type Store interface {
	Get(context.Context, uint64) ([]byte, error)
	Insert(context.Context, []Record) error
	Update(context.Context, Record) error
	Delete(context.Context, uint64) error
	Scan(context.Context, uint64, int) ([]Record, error)
	Close() error
}

type Info struct {
	ID           string   `json:"id"`
	Version      string   `json:"engine_version"`
	Driver       string   `json:"driver_version"`
	Durability   string   `json:"durability"`
	Capabilities []string `json:"capabilities"`
}

type Adapter struct {
	ID, Module, Durability string
	Open                   func(string) (Store, string, error)
}

var All = []Adapter{
	{"sqlite", "github.com/mattn/go-sqlite3", "WAL, synchronous=FULL, serialized writers, eight connections", openSQLite},
	{"duckdb", "github.com/duckdb/duckdb-go/v2", "File-backed WAL commits, four execution threads, eight connections, serialized writers", openDuck},
	{"bbolt", "go.etcd.io/bbolt", "Synchronous write transactions, mmap", openBolt},
	{"badger", "github.com/dgraph-io/badger/v4", "SyncWrites=true, conflict detection enabled", openBadger},
	{"pebble", "github.com/cockroachdb/pebble", "WAL enabled, Sync on each batch, serialized writers", openPebble},
	{"goleveldb", "github.com/syndtr/goleveldb", "WAL enabled, Sync on each batch, serialized writers", openLevel},
	{"lmdb", "github.com/PowerDNS/lmdb-go", "Synchronous commit, mmap, 8 GiB map and 512 reader slots", openLMDB},
}

func Find(id string) (Adapter, error) {
	for _, adapter := range All {
		if adapter.ID == id {
			return adapter, nil
		}
	}
	return Adapter{}, fmt.Errorf("unknown engine %q", id)
}

func (a Adapter) Describe(nativeVersion string) Info {
	version := "unknown"
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range build.Deps {
			if dep.Path == a.Module {
				version = dep.Version
				break
			}
		}
	}
	if nativeVersion == "" {
		nativeVersion = version
	}
	return Info{a.ID, nativeVersion, a.Module + " " + version, a.Durability, []string{"get", "insert", "update", "delete", "scan", "atomic_batch", "reopen"}}
}

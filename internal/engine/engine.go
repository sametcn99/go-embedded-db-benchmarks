// Package engine defines the storage contract shared by all workloads.
package engine

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
)

var (
	ErrMissing = errors.New("key does not exist")
	ErrExists  = errors.New("key already exists")
)

type Record struct {
	Key   uint64
	Value []byte
}

// Store owns returned bytes and implements atomic insert of complete batches.
// Workloads use nonnegative keys that fit in a signed 64-bit SQL integer.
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
	Capabilities           []string
}

func fullAdapter(id, module, durability string, open func(string) (Store, string, error)) Adapter {
	return Adapter{id, module, durability, open, []string{"get", "insert", "update", "delete", "scan", "atomic_batch", "reopen"}}
}

var All = []Adapter{
	fullAdapter("sqlite", "github.com/mattn/go-sqlite3", "WAL, synchronous=FULL, serialized writers, eight connections", openSQLite),
	fullAdapter("duckdb", "github.com/duckdb/duckdb-go/v2", "File-backed WAL commits, four execution threads, eight connections, serialized writers", openDuck),
	fullAdapter("bbolt", "go.etcd.io/bbolt", "Synchronous write transactions, mmap", openBolt),
	fullAdapter("badger", "github.com/dgraph-io/badger/v4", "SyncWrites=true, conflict detection enabled", openBadger),
	fullAdapter("pebble", "github.com/cockroachdb/pebble", "WAL enabled, Sync on each batch, serialized writers", openPebble),
	fullAdapter("goleveldb", "github.com/syndtr/goleveldb", "WAL enabled, Sync on each batch, serialized writers", openLevel),
	fullAdapter("lmdb", "github.com/PowerDNS/lmdb-go", "Synchronous commit, mmap, 8 GiB map and 512 reader slots", openLMDB),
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
	return Info{a.ID, nativeVersion, a.Module + " " + version, a.Durability, slices.Clone(a.Capabilities)}
}

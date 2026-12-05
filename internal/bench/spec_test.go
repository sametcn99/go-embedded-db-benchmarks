package bench

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestFixtureVectors(t *testing.T) {
	raw, err := os.ReadFile("../../docs/fixture-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Seed, Key, Revision uint64
		Size                int
		Hex                 string
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		got := hex.EncodeToString(Value(vector.Seed, vector.Key, vector.Revision, vector.Size))
		if got != vector.Hex {
			t.Errorf("got %s, want %s", got, vector.Hex)
		}
	}
}

func TestHTTPTrace(t *testing.T) {
	scenarios, _, err := Catalog("full")
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range scenarios {
		if scenario.Layer != "http" {
			continue
		}
		counts := make(map[string]int)
		written := make(map[uint64]bool)
		for i := range scenario.Operations {
			op := plan(scenario, Seed, i)
			counts[op.Kind]++
			if op.Kind != "get" {
				if op.Key < uint64(scenario.Records/2) || written[op.Key] {
					t.Fatalf("%s writes to a shared key %d", scenario.ID, op.Key)
				}
				written[op.Key] = true
			}
		}
		if counts["get"] != 8500 || counts["insert"] != 500 || counts["update"] != 500 || counts["delete"] != 500 {
			t.Fatalf("%s: unexpected operation counts %v", scenario.ID, counts)
		}
	}
}

func TestNearestRank(t *testing.T) {
	d := distribution([]int64{9, 7, 6, 5, 2, 1, 8, 3, 4, 10})
	if d.P50 != 5 || d.P95 != 10 || d.P99 != 10 || d.Buckets[0] != 1 || d.Buckets[3] != 3 {
		t.Fatalf("invalid distribution: %+v", d)
	}
}

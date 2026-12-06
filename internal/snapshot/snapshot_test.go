package snapshot

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshot.json")
	snap := &Snapshot{Sessions: []Session{{Name: "work"}}}
	var writes sync.WaitGroup
	for range 20 {
		writes.Go(func() {
			if err := snap.Save(path); err != nil {
				t.Errorf("save snapshot: %v", err)
			}
		})
	}
	writes.Wait()
	saved, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Sessions) != 1 || saved.Sessions[0].Name != "work" {
		t.Fatalf("unexpected snapshot: %+v", saved)
	}
}

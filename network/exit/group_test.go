package exit

import (
	"encoding/json"
	"fastcat.local/platform/api"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestGroupDurability(t *testing.T) {
	l := &Ledger{Dir: t.TempDir()}
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			if err := l.record("grant", []string{"a", "b"}[i%2], 1, 3); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	files, err := os.ReadDir(l.Dir)
	if err != nil {
		t.Fatal(err)
	}
	totals := map[string]int64{}
	for _, file := range files {
		data, e := os.ReadFile(filepath.Join(l.Dir, file.Name()))
		var u api.Usage
		if e != nil || json.Unmarshal(data, &u) != nil || u.Grant != "grant" {
			t.Fatal("invalid receipt")
		}
		totals[u.Entrance] += u.Up + u.Down
	}
	t.Log(len(files), "files")
	if totals["a"] != 200 || totals["b"] != 200 {
		t.Fatal(totals)
	}
}

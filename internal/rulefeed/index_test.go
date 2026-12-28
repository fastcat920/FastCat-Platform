package rulefeed

import (
	"fastcat.local/platform/network/split"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestRealIndex(t *testing.T) {
	lists := samples(t)
	var files [3][]byte
	var size int
	for i, rows := range lists {
		file, e := split.Pack(rows)
		if e != nil {
			t.Fatal(e)
		}
		files[i] = file
		size += len(file)
	}
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	lib, e := split.Load(files)
	if e != nil {
		t.Fatal(e)
	}
	runtime.GC()
	runtime.ReadMemStats(&b)
	runtime.KeepAlive(files)
	t.Log("gzip bytes", size, "heap delta", int64(b.HeapAlloc)-int64(a.HeapAlloc))
	rng := rand.New(rand.NewPCG(1, 2))
	p := split.NewWithLibrary(split.Config{}, lib)
	for _, set := range [][]string{lists[0], lists[1], lists[2]} {
		var durations []time.Duration
		for range 10000 {
			h := set[rng.IntN(len(set))]
			for k, c := range h {
				if c == '/' {
					h = h[:k]
					break
				}
			}
			start := time.Now()
			hit := p.Direct(h)
			durations = append(durations, time.Since(start))
			if !hit && h != "google.cn" {
				t.Fatalf("miss %q (check exceptions)", h)
			}
		}
		slices.Sort(durations)
		t.Log("p95", durations[9500])
	}
	files[0][len(files[0])-5] ^= 1
	if _, e := split.Load(files); e == nil {
		t.Fatal("damaged file")
	}
}

package rulefeed

import (
	"os"
	"path/filepath"
	"testing"
)

func samples(t testing.TB) (out [3][]string) {
	t.Helper()
	dir := os.Getenv("FCP_SPLIT_FIXTURES")
	if dir == "" {
		t.Skip("set FCP_SPLIT_FIXTURES for public rule data")
	}
	for i, f := range []string{"domains", "china.txt", "china6.txt"} {
		b, e := os.ReadFile(filepath.Join(dir, f))
		if e != nil {
			t.Fatal(e)
		}
		out[i], e = Parse(i, b)
		if e != nil {
			t.Fatal(e)
		}
		t.Log(f, len(out[i]))
	}
	return
}
func TestSources(t *testing.T) { samples(t) }
func TestInvalid(t *testing.T) {
	for i, tests := range [][]string{{"", "<html>", "server=/*/1.1.1.1", "server=/a..cn/1.1.1.1", "server=/com/1.1.1.1"}, {"0.0.0.0/0", "10.0.0.0/8", "1.1.1.1/24", "::/0"}, {"::/0", "fd00::/8", "1.1.1.0/24"}} {
		for _, val := range tests {
			if _, e := Parse(i, []byte(val)); e == nil {
				t.Error(i, val)
			}
		}
	}
	v, e := Parse(0, []byte("#server=/x.cn/1.1.1.1\nserver=/A.cn/1.1.1.1\nserver=/a.cn/1.1.1.1"))
	if e != nil || len(v) != 1 || v[0] != "a.cn" {
		t.Fatal(v, e)
	}
}

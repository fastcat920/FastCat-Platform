package fcboard

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

func TestLargeCompressedBackup(t *testing.T) {
	var panel bytes.Buffer
	w, err := gzip.NewWriterLevel(&panel, gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}
	line := []byte("-- " + strings.Repeat("x", 65532) + "\n")
	for range 1100 {
		if _, err := w.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	w.Write([]byte("CREATE TABLE `v2_user` (\n`id` int\n);\nINSERT INTO `v2_user` VALUES (1);\n"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if panel.Len() <= 64<<20 {
		t.Fatal("fixture too small")
	}
	pg := "COPY public.dg_users (id) FROM stdin;\n1\n\\.\n"
	out, err := Convert(t.Context(), []Input{{uint32(panel.Len()), &panel}, {uint32(len(pg)), strings.NewReader(pg)}, {}})
	if err != nil || !bytes.Contains(out, []byte(`"v2_user":1`)) || !bytes.Contains(out, []byte(`"dg_users":1`)) {
		t.Fatalf("preview failed: %s %v", out, err)
	}
}

func TestBoundedConversion(t *testing.T) {
	for _, tc := range []struct {
		code string
		want error
	}{
		{"print('x'*65536)", ErrOutputLimit},
		{"raise MemoryError", ErrMemory},
	} {
		if _, err := convert(t.Context(), nil, tc.code, 128, 768); err != tc.want {
			t.Fatalf("got %v, want %v", err, tc.want)
		}
	}
}

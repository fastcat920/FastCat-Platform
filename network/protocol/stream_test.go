package protocol

import (
	"bytes"
	"testing"
)

func TestFramedDatagrams(t *testing.T) {
	var wire bytes.Buffer
	for _, size := range []int{1, 1200, 1472, 4096, 65507} {
		packet := bytes.Repeat([]byte{byte(size)}, size)
		if e := WritePacket(&wire, packet); e != nil {
			t.Fatal(e)
		}
	}
	for _, size := range []int{1, 1200, 1472, 4096, 65507} {
		b := make([]byte, 65535)
		n, e := ReadPacket(&wire, b)
		if e != nil || n != size || !bytes.Equal(b[:n], bytes.Repeat([]byte{byte(size)}, size)) {
			t.Fatal(size, n, e)
		}
	}
	if WritePacket(&wire, make([]byte, 65508)) == nil || WritePacket(&wire, nil) == nil {
		t.Fatal("invalid frame")
	}
}

func TestSizedPacket(t *testing.T) {
	var wire bytes.Buffer
	for _, n := range []int{1, 1472, 4096, 65507, 12} {
		payload := bytes.Repeat([]byte{7}, n)
		if err := WritePacket(&wire, payload); err != nil {
			t.Fatal(err)
		}
		got, err := ReadSizedPacket(&wire, make([]byte, 1536))
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatal(n, err)
		}
	}
	for _, frame := range [][]byte{{0, 0}, {255, 255}, {0, 3, 4}} {
		if _, e := ReadSizedPacket(bytes.NewReader(frame), nil); e == nil {
			t.Fatal(frame)
		}
	}
}

type countWrites struct{ calls int }

func (w *countWrites) Write(b []byte) (int, error) { w.calls++; return len(b), nil }
func TestSmallFrameSingleWrite(t *testing.T) {
	w := new(countWrites)
	if err := WritePacket(w, make([]byte, 1200)); err != nil || w.calls != 1 {
		t.Fatal(err, w.calls)
	}
}

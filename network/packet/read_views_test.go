package packet

import (
	"bytes"
	"testing"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

func TestReadPacketViews(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reserve int
		header  string
	}{
		{"unreserved", 0, ""},
		{"unused-first-view", 20, ""},
		{"partial-reservation", 20, "HEAD"},
		{"fully-used", 4, "HEAD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Stack{ctx: t.Context(), nic: channel.New(1, MTU, "")}
			defer p.nic.Close()
			payload := buffer.MakeWithData([]byte("first"))
			second := buffer.MakeWithData([]byte("second"))
			payload.Merge(&second)
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{ReserveHeaderBytes: tc.reserve, Payload: payload})
			defer pkt.DecRef()
			if tc.header != "" {
				copy(pkt.NetworkHeader().Push(len(tc.header)), tc.header)
			}
			var list stack.PacketBufferList
			list.PushBack(pkt)
			queue := func() {
				t.Helper()
				if n, err := p.nic.WritePackets(list); n != 1 || err != nil {
					t.Fatal(n, err)
				}
			}
			want := tc.header + "firstsecond"
			queue()
			got := p.Read()
			if string(got) != want {
				t.Fatalf("Read = %q, want %q", got, want)
			}
			got[0] ^= 0xff
			for _, wait := range []bool{false, true} {
				dst := bytes.Repeat([]byte{0xfe}, len(want)+1)
				queue()
				if n := p.ReadInto(dst[:len(want)-1], wait); n != 0 || !bytes.Equal(dst, bytes.Repeat([]byte{0xfe}, len(dst))) {
					t.Fatal("partial write to short buffer")
				}
				if p.ReadInto(dst, false) != 0 {
					t.Fatal("short read left packet queued")
				}
				queue()
				if n := p.ReadInto(dst, wait); n != len(want) || string(dst[:n]) != want || dst[n] != 0xfe {
					t.Fatalf("ReadInto = %d, %x", n, dst)
				}
			}
		})
	}
}

func BenchmarkCopyPacketViews(b *testing.B) {
	payload := buffer.MakeWithData(make([]byte, 1200))
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{ReserveHeaderBytes: 64, Payload: payload})
	defer pkt.DecRef()
	pkt.NetworkHeader().Push(20)
	dst := make([]byte, pkt.Size())
	b.SetBytes(int64(len(dst)))
	b.ReportAllocs()
	for b.Loop() {
		if copyPacketViews(dst, pkt) != len(dst) {
			b.Fatal("short copy")
		}
	}
}

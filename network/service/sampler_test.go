package service

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"fastcat.local/platform/api"
)

func procFixture(t testing.TB, files map[string]string) string {
	t.Helper()
	dir := t.TempDir() + "/"
	for name, data := range files {
		if err := os.WriteFile(dir+name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSampleSockets(t *testing.T) {
	dir := procFixture(t, map[string]string{
		"tcp":  " sl local_address rem_address st tx_queue\n 0: 0100007F:01BB 00000000:0000 0A 0\n1:\t0100007F:01BB 11:AB 01\n2: 0100007F:bad! 00:00 0A\n3: 00:0000 00:00 0A\n4: 00:10000 00:00 0A\n5: 00:01BB 00:00\n",
		"tcp6": " 0: 00000000000000000000000000000000:01BB 00:00 0A\n 1: 00:0050 00:00 0A\n 2: 00:0050 00:00 01\n",
		"udp":  " 0: 00:01BB 00:00 07\n 1: 00:0035 00:00 07\n 2: 00:0035 00:00 01\n",
		"udp6": " 0: 00:0035 00:00 07\n 1: 00:2222 00:00 0A\n",
	})
	var info api.MachineInfo
	sampleSockets(dir, &info)
	if info.Connections != 2 || !slices.Equal(info.Ports, []string{"tcp/443", "tcp/80", "udp/443", "udp/53"}) {
		t.Fatal(info.Connections, info.Ports)
	}
}

func TestSampleSocketLimit(t *testing.T) {
	var rows strings.Builder
	for i := 1; i <= 2050; i++ {
		rows.WriteString("0: 00:" + strconv.FormatInt(int64(i), 16) + " 00:00 0A\n")
	}
	rows.WriteString("1: 00:1234 00:00 01\n")
	dir := procFixture(t, map[string]string{"tcp": rows.String(), "udp": "0: 00:0035 00:00 07\n"})
	var info api.MachineInfo
	sampleSockets(dir, &info)
	if len(info.Ports) != 2048 || !slices.Contains(info.Ports, "tcp/2048") || slices.Contains(info.Ports, "tcp/2049") || info.Connections != 1 {
		t.Fatal(len(info.Ports), info.Connections)
	}
}

func BenchmarkSamplerSockets(b *testing.B) {
	const established = "  49: 0100007F:81F2 0100007F:01BB 01 00000000:00000000 02:0000D3C0 00000000  1000 0 42323 1 0000000000000000 20 4 30 10 -1\n"
	dir := procFixture(b, map[string]string{"tcp": " 0: 00000000:01BB 00:00 0A\n" + strings.Repeat(established, 1000), "tcp6": "", "udp": "", "udp6": ""})
	b.ReportAllocs()
	for b.Loop() {
		var info api.MachineInfo
		sampleSockets(dir, &info)
		if info.Connections != 1000 || !slices.Equal(info.Ports, []string{"tcp/443"}) {
			b.Fatal(info.Connections, info.Ports)
		}
	}
}

func TestReadFieldsEarlyStop(t *testing.T) {
	dir := procFixture(t, map[string]string{"stat": "short\ncpu 1 2 3 4 5 6\ncpu0 1 2 3 4 5 6\n"})
	count := 0
	readFields(dir+"stat", func(fields []string) bool {
		count++
		return len(fields) >= 6 && fields[0] == "cpu"
	})
	if count != 2 {
		t.Fatalf("read %d rows", count)
	}
}

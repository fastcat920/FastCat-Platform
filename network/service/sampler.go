package service

import (
	"bufio"
	"bytes"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/api"
)

// Version is set by the release build. Never include OS environment or a
// process listing in telemetry.
var Version = "dev"

type Sampler struct {
	previous            time.Time
	rx, tx, total, idle int64
}

// Stop scanning once the callback has all the fields it needs.
func readFields(path string, done func([]string) bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	var fields [20]string
	for scan.Scan() {
		i := 0
		for part := range strings.FieldsSeq(scan.Text()) {
			if i == len(fields) {
				break
			}
			fields[i] = part
			i++
		}
		if done(fields[:i]) {
			return
		}
	}
}
func decimal(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
func pct(n, d int64) int {
	if d <= 0 {
		return 0
	}
	return min(100, max(0, int(float64(n)*100/float64(d))))
}
func (s *Sampler) Sample() api.MachineInfo {
	info := api.MachineInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, Build: Version, Ports: []string{}}
	if runtime.GOOS != "linux" {
		return info
	}
	readFields("/proc/uptime", func(f []string) bool {
		if len(f) > 0 {
			seconds, _, _ := strings.Cut(f[0], ".")
			info.Uptime = max(0, decimal(seconds))
		}
		return false
	})
	var ram, available, down, up int64
	var haveRAM, haveAvailable bool
	readFields("/proc/meminfo", func(f []string) bool {
		if len(f) < 2 {
			return false
		}
		switch f[0] {
		case "MemTotal:":
			ram, haveRAM = decimal(f[1]), true
		case "MemAvailable:":
			available, haveAvailable = decimal(f[1]), true
		}
		return haveRAM && haveAvailable
	})
	info.RAM = pct(ram-available, ram)
	readFields("/proc/stat", func(f []string) bool {
		if len(f) < 6 || f[0] != "cpu" {
			return false
		}
		var sum int64
		for _, x := range f[1:min(9, len(f))] {
			sum += decimal(x)
		}
		idle := decimal(f[4]) + decimal(f[5])
		if s.total != 0 {
			info.CPU = pct(sum-s.total-idle+s.idle, sum-s.total)
		}
		s.total, s.idle = sum, idle
		return true
	})
	readFields("/proc/net/dev", func(f []string) bool {
		if len(f) >= 17 && strings.HasSuffix(f[0], ":") && f[0] != "lo:" {
			down += decimal(f[1])
			up += decimal(f[9])
		}
		return false
	})
	now := time.Now()
	if dt := now.Sub(s.previous).Seconds(); dt > 0 && !s.previous.IsZero() {
		info.Rx = max(0, int64(float64(down-s.rx)/dt))
		info.Tx = max(0, int64(float64(up-s.tx)/dt))
	}
	s.rx, s.tx, s.previous = down, up, now
	sampleSockets("/proc/net/", &info)
	info.Disk = diskUsage()
	return info
}

// socketFields borrows the local endpoint and state until the scanner advances.
// The queue, timers, inode and kernel-specific tail fields are not needed.
func socketFields(row []byte) (local, state []byte) {
	i := 0
	for field := range bytes.FieldsSeq(row) {
		i++
		switch i {
		case 2:
			local = field
		case 4:
			return local, field
		}
	}
	return nil, nil
}

func sampleSockets(dir string, info *api.MachineInfo) {
	type listener struct {
		tcp  bool
		port uint16
	}
	occupied := make(map[listener]struct{})
	for _, name := range []string{"tcp", "tcp6", "udp", "udp6"} {
		f, err := os.Open(dir + name)
		if err != nil {
			continue
		}
		tcp := name[:3] == "tcp"
		listenState := "07"
		if tcp {
			listenState = "0A"
		}
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			local, state := socketFields(scan.Bytes())
			if tcp && string(state) == "01" {
				info.Connections++
			}
			if len(occupied) >= 2048 || string(state) != listenState {
				continue
			}
			_, raw, ok := bytes.Cut(local, []byte(":"))
			if !ok {
				continue
			}
			n, err := strconv.ParseUint(string(raw), 16, 16)
			if err == nil && n > 0 {
				occupied[listener{tcp, uint16(n)}] = struct{}{}
			}
		}
		f.Close()
	}
	for p := range occupied {
		protocol := "udp/"
		if p.tcp {
			protocol = "tcp/"
		}
		info.Ports = append(info.Ports, protocol+strconv.Itoa(int(p.port)))
	}
	slices.Sort(info.Ports)
}

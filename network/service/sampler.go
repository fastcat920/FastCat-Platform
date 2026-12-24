package service

import (
	"bufio"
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

func readFields(path string, fn func([]string)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		fn(strings.Fields(scan.Text()))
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
	readFields("/proc/uptime", func(f []string) {
		if len(f) > 0 {
			seconds, _, _ := strings.Cut(f[0], ".")
			info.Uptime = max(0, decimal(seconds))
		}
	})
	var ram, available, down, up int64
	readFields("/proc/meminfo", func(f []string) {
		if len(f) < 2 {
			return
		}
		switch f[0] {
		case "MemTotal:":
			ram = decimal(f[1])
		case "MemAvailable:":
			available = decimal(f[1])
		}
	})
	info.RAM = pct(ram-available, ram)
	readFields("/proc/stat", func(f []string) {
		if len(f) < 6 || f[0] != "cpu" {
			return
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
	})
	readFields("/proc/net/dev", func(f []string) {
		if len(f) >= 17 && strings.HasSuffix(f[0], ":") && f[0] != "lo:" {
			down += decimal(f[1])
			up += decimal(f[9])
		}
	})
	now := time.Now()
	if dt := now.Sub(s.previous).Seconds(); dt > 0 && !s.previous.IsZero() {
		info.Rx = max(0, int64(float64(down-s.rx)/dt))
		info.Tx = max(0, int64(float64(up-s.tx)/dt))
	}
	s.rx, s.tx, s.previous = down, up, now
	occupied := map[string]bool{}
	for _, name := range []string{"tcp", "tcp6", "udp", "udp6"} {
		readFields("/proc/net/"+name, func(f []string) {
			if len(f) < 4 {
				return
			}
			if f[3] == "01" && name[:3] == "tcp" {
				info.Connections++
			}
			if (name[:3] == "tcp" && f[3] != "0A") || (name[:3] == "udp" && f[3] != "07") {
				return
			}
			_, raw, _ := strings.Cut(f[1], ":")
			n, e := strconv.ParseUint(raw, 16, 16)
			if e == nil && n > 0 && len(occupied) < 2048 {
				occupied[name[:3]+"/"+strconv.Itoa(int(n))] = true
			}
		})
	}
	for p := range occupied {
		info.Ports = append(info.Ports, p)
	}
	slices.Sort(info.Ports)
	info.Disk = diskUsage()
	return info
}

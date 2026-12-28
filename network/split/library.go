package split

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"sort"
	"strings"
)

// Library is immutable. Only the compact domain string and its offsets survive loading.
type Library struct {
	names  string
	ends   []uint32
	ranges [2][]netip.Prefix
}

const MaxPacked = 3 << 20
const MaxPlain = 12 << 20

var ErrRules = errors.New("invalid rule object")

func Pack(lines []string) ([]byte, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	for _, line := range lines {
		if _, e := io.WriteString(z, line+"\n"); e != nil {
			return nil, e
		}
	}
	if e := z.Close(); e != nil {
		return nil, e
	}
	if b.Len() > MaxPacked {
		return nil, ErrRules
	}
	return b.Bytes(), nil
}
func unpack(raw []byte) (string, error) {
	if len(raw) > MaxPacked {
		return "", ErrRules
	}
	z, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return "", ErrRules
	}
	defer z.Close()
	var b strings.Builder
	if len(raw) >= 4 {
		// ISIZE is only a capacity hint. Bound it by the compressed size
		// and keep the independent decompression limit and CRC checks.
		hint := binary.LittleEndian.Uint32(raw[len(raw)-4:])
		b.Grow(int(min(hint, uint32(len(raw)*4), uint32(MaxPlain))))
	}
	n, e := io.Copy(&b, io.LimitReader(z, MaxPlain+1))
	if e != nil || n == 0 || n > MaxPlain || !strings.HasSuffix(b.String(), "\n") {
		return "", ErrRules
	}
	return b.String(), nil
}
func Load(objects [3][]byte) (*Library, error) {
	return LoadEach(func(i int) ([]byte, error) { return objects[i], nil })
}

// LoadEach validates one compressed object at a time. No partially built
// index is published if any file fails validation.
func LoadEach(read func(int) ([]byte, error)) (*Library, error) {
	l := &Library{}
	for i := range 3 {
		raw, err := read(i)
		if err != nil {
			return nil, err
		}
		data, e := unpack(raw)
		if e != nil {
			return nil, e
		}
		count := strings.Count(data, "\n")
		if count > 400000 {
			return nil, ErrRules
		}
		if i == 0 {
			l.names = data
			l.ends = make([]uint32, 1, count+1)
			prev := ""
			for line := range strings.SplitSeq(strings.TrimSuffix(data, "\n"), "\n") {
				if !ValidName(line) || (!strings.Contains(line, ".") && line != "cn") || line <= prev {
					return nil, ErrRules
				}
				prev = line
				l.ends = append(l.ends, l.ends[len(l.ends)-1]+uint32(len(line)+1))
			}
		} else {
			if count > 50000 {
				return nil, ErrRules
			}
			ps := make([]netip.Prefix, 0, count)
			for v := range strings.SplitSeq(strings.TrimSuffix(data, "\n"), "\n") {
				p, e := netip.ParsePrefix(v)
				if e != nil || !ValidRange(p, i) {
					return nil, ErrRules
				}
				ps = append(ps, p)
			}
			sort.Slice(ps, func(a, b int) bool { return ps[a].Addr().Less(ps[b].Addr()) })
			for j := 1; j < len(ps); j++ {
				if ps[j-1].Overlaps(ps[j]) {
					return nil, ErrRules
				}
			}
			l.ranges[i-1] = ps
		}
	}
	return l, nil
}
func (l *Library) name(i int) string { return l.names[l.ends[i] : l.ends[i+1]-1] }
func (l *Library) domain(h string) bool {
	for {
		i := sort.Search(len(l.ends)-1, func(i int) bool { return l.name(i) >= h })
		if i < len(l.ends)-1 && l.name(i) == h {
			return true
		}
		_, rest, ok := strings.Cut(h, ".")
		if !ok {
			return false
		}
		h = rest
	}
}
func (l *Library) ip(a netip.Addr) bool {
	p := l.ranges[0]
	if a.Is6() {
		p = l.ranges[1]
	}
	j := sort.Search(len(p), func(j int) bool { return p[j].Addr().Compare(a) > 0 })
	return j > 0 && p[j-1].Contains(a)
}

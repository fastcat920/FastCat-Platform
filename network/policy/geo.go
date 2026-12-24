package policy

import (
	"context"
	"fmt"
	"google.golang.org/protobuf/encoding/protowire"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Only read the requested country codes. Wire fields follow V2Ray's
// GeoSiteList / GeoIPList, including the four Domain.Type variants.
type geoSet struct {
	suffix, exact map[string]bool
	substr        []string
	patterns      []*regexp.Regexp
	networks      map[int]map[netip.Prefix]bool
}

func (g *geoSet) domain(h string) bool {
	if g.exact[h] {
		return true
	}
	for s := h; s != ""; {
		if g.suffix[s] {
			return true
		}
		_, s, _ = strings.Cut(s, ".")
	}
	for _, s := range g.substr {
		if strings.Contains(h, s) {
			return true
		}
	}
	for _, r := range g.patterns {
		if r.MatchString(h) {
			return true
		}
	}
	return false
}
func (g *geoSet) ip(a netip.Addr) bool {
	for bits, m := range g.networks {
		if bits <= a.BitLen() && m[netip.PrefixFrom(a, bits).Masked()] {
			return true
		}
	}
	return false
}
func eachField(data []byte, fn func(int, []byte, uint64) error) error {
	for len(data) > 0 {
		k, t, n := protowire.ConsumeTag(data)
		if n < 0 {
			return ErrPolicy
		}
		data = data[n:]
		var b []byte
		var v uint64
		switch t {
		case protowire.BytesType:
			b, n = protowire.ConsumeBytes(data)
		case protowire.VarintType:
			v, n = protowire.ConsumeVarint(data)
		default:
			n = protowire.ConsumeFieldValue(k, t, data)
		}
		if n < 0 {
			return ErrPolicy
		}
		if err := fn(int(k), b, v); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}
func decodeSet(data []byte, key string) (*geoSet, error) {
	kind, code, _ := strings.Cut(key, ":")
	g := &geoSet{suffix: map[string]bool{}, exact: map[string]bool{}, networks: map[int]map[netip.Prefix]bool{}}
	count := 0
	err := eachField(data, func(k int, b []byte, _ uint64) error {
		if k != 1 {
			return nil
		}
		var name string
		if e := eachField(b, func(k int, b []byte, _ uint64) error {
			if k == 1 {
				name = string(b)
			}
			return nil
		}); e != nil {
			return e
		}
		if !strings.EqualFold(name, code) {
			return nil
		}
		return eachField(b, func(k int, b []byte, v uint64) error {
			if k == 3 && kind == "geoip" && v != 0 {
				return ErrPolicy
			}
			if k != 2 {
				return nil
			}
			var text []byte
			var num uint64
			if err := eachField(b, func(k int, b []byte, v uint64) error {
				if k == 1 || k == 2 {
					if b != nil {
						text = b
					} else {
						num = v
					}
				}
				return nil
			}); err != nil || len(text) == 0 {
				return ErrPolicy
			}
			count++
			if kind == "geoip" {
				a, ok := netip.AddrFromSlice(text)
				if !ok || num > uint64(a.BitLen()) {
					return ErrPolicy
				}
				bits := int(num)
				if g.networks[bits] == nil {
					g.networks[bits] = map[netip.Prefix]bool{}
				}
				g.networks[bits][netip.PrefixFrom(a, bits).Masked()] = true
			} else {
				s := strings.ToLower(string(text))
				switch num {
				case 0:
					g.substr = append(g.substr, s)
				case 1:
					r, e := regexp.Compile(string(text))
					if e != nil {
						return ErrPolicy
					}
					g.patterns = append(g.patterns, r)
				case 2:
					g.suffix[s] = true
				case 3:
					g.exact[s] = true
				default:
					return ErrPolicy
				}
			}
			return nil
		})
	})
	if err != nil || count == 0 {
		return nil, fmt.Errorf("%w: %s", ErrPolicy, key)
	}
	return g, nil
}

var geoLock sync.Mutex
var geoName = regexp.MustCompile("^(geosite|geoip):[a-zA-Z0-9_.!-]{1,96}$")

func readSet(ctx context.Context, dir, key string) (*geoSet, error) {
	geoLock.Lock()
	defer geoLock.Unlock()
	kind, _, _ := strings.Cut(key, ":")
	path := filepath.Join(dir, kind+".dat")
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > 24*time.Hour {
		sub, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(sub, "GET", "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/"+kind+".dat", nil)
		if resp, e := http.DefaultClient.Do(req); e == nil {
			defer resp.Body.Close()
			if resp.StatusCode == 200 {
				data, e := io.ReadAll(io.LimitReader(resp.Body, (64<<20)+1))
				if e == nil && len(data) <= 64<<20 {
					if g, e := decodeSet(data, key); e == nil {
						if f, e := os.CreateTemp(dir, ".geo-"); e == nil {
							defer os.Remove(f.Name())
							_, w := f.Write(data)
							if f.Close() == nil && w == nil {
								_ = os.Rename(f.Name(), path)
							}
						}
						return g, nil
					}
				}
			}
		}
	}
	if err != nil || info.Size() > 64<<20 {
		return nil, ErrPolicy
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	return decodeSet(data, key)
}

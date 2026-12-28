// Package rulefeed downloads only the three configured upstream lists.
package rulefeed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fastcat.local/platform/network/split"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

var Sources = [3]string{
	"https://raw.githubusercontent.com/felixonmars/dnsmasq-china-list/master/accelerated-domains.china.conf",
	"https://gaoyifan.github.io/china-operator-ip/china.txt",
	"https://gaoyifan.github.io/china-operator-ip/china6.txt",
}

const MaxSource = 16 << 20

var fetchClient = &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func Fetch(ctx context.Context, i int, tag string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", Sources[i], nil)
	if err != nil {
		return nil, "", err
	}
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	res, err := fetchClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == 304 && tag != "" {
		return nil, tag, nil
	}
	if res.StatusCode != 200 {
		return nil, "", fmt.Errorf("source %d: HTTP %d", i, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxSource+1))
	if err != nil || len(data) == 0 || len(data) > MaxSource {
		return nil, "", errors.New("invalid source size")
	}
	return data, res.Header.Get("ETag"), nil
}

func Parse(i int, data []byte) ([]string, error) {
	if i < 0 || i > 2 || len(data) > MaxSource {
		return nil, errors.New("invalid source")
	}
	s := bufio.NewScanner(bytes.NewReader(data))
	var items []string
	for line := 1; s.Scan(); line++ {
		v := strings.TrimSpace(s.Text())
		if v == "" || strings.HasPrefix(v, "#") {
			continue
		}
		invalid := func() error { return fmt.Errorf("invalid source %d line %d", i, line) }
		if i == 0 {
			fields := strings.Split(v, "/")
			if len(fields) != 3 || fields[0] != "server=" {
				return nil, invalid()
			}
			if _, err := netip.ParseAddr(fields[2]); err != nil {
				return nil, invalid()
			}
			v = strings.ToLower(strings.TrimSuffix(fields[1], "."))
			if !split.ValidName(v) {
				return nil, invalid()
			}
			// Do not give an upstream list control of entire new TLDs.
			if !strings.Contains(v, ".") && v != "cn" {
				continue
			}
		} else {
			p, err := netip.ParsePrefix(v)
			if err != nil || !split.ValidRange(p, i) {
				return nil, invalid()
			}
			v = p.String()
		}
		items = append(items, v)
		if len(items) > 400000 {
			return nil, errors.New("too many rules")
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("empty rules")
	}
	slices.Sort(items)
	return slices.Compact(items), nil
}

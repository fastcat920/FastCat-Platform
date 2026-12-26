package client

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"
)

type originError struct{ error }

func (e originError) Unwrap() error { return e.error }

// Origins belongs to a single engine and is shared by copies used by live connections.
type Origins struct {
	mu        sync.Mutex
	urls      []string
	current   string
	exhausted bool
	until     int64
}

func (o *Origins) Set(urls []string, until int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !slices.Equal(urls, o.urls) {
		o.urls = slices.Clone(urls)
		o.current = ""
		o.exhausted = false
	}
	o.until = until
}
func (o *Origins) Exhausted() bool { o.mu.Lock(); defer o.mu.Unlock(); return o.exhausted }
func (o *Origins) choices() ([]string, int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	urls := slices.Clone(o.urls)
	if i := slices.Index(urls, o.current); i > 0 {
		copy(urls[1:i+1], urls[:i])
		urls[0] = o.current
	}
	return urls, o.until
}
func (o *Origins) mark(url string, urls []string, until int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.until != until || len(o.urls) != len(urls) || !slices.Contains(o.urls, urls[0]) {
		return
	}
	o.current = url
	o.exhausted = url == ""
}
func (c Client) withOrigins(ctx context.Context, method, path string, input, out any, version string) error {
	origins := c.Origins
	urls, until := origins.choices()
	if len(urls) == 0 {
		c.Origins = nil
		return c.single(ctx, method, path, input, out, version)
	}
	var last error
	for i, url := range urls {
		if time.Now().Unix() >= until {
			return errors.New("expired API configuration")
		}
		c.Base = url
		budget := 12 * time.Second
		if d, ok := ctx.Deadline(); ok {
			budget = time.Until(d)
		}
		if i < len(urls)-1 && method == "GET" {
			budget = min(4*time.Second, budget/time.Duration(len(urls)-i))
		}
		sub, cancel := context.WithTimeout(ctx, budget)
		last = c.single(sub, method, path, input, out, version)
		cancel()
		var failure originError
		if !errors.As(last, &failure) {
			origins.mark(url, urls, until)
			return last
		}
		if ctx.Err() != nil {
			return last
		}
		if method != http.MethodGet {
			// Never replay an uncertain write. Rotate only the next independent request.
			if len(urls) > 1 {
				origins.mark(urls[1], urls, until)
			} else {
				origins.mark("", urls, until)
			}
			return last
		}
	}
	origins.mark("", urls, until)
	return last
}

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"fastcat.local/platform/sdk/remote"
)

// Check every mirror separately. Normal clients tolerate a stale or failed
// mirror, but a deployment check must prove that each one serves the release.
func checkMirrors(ctx context.Context, boot remote.Bootstrap, want []byte, transport http.RoundTripper, out io.Writer) error {
	now := time.Now()
	doc, err := boot.Verify(want, now)
	if err != nil {
		return err
	}
	if transport == nil {
		tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}
		defer tr.CloseIdleConnections()
		transport = tr
	}
	type result struct {
		state    string
		revision int64
	}
	results := make([]result, len(boot.URLs))
	var wg sync.WaitGroup
	for i, url := range boot.URLs {
		wg.Go(func() {
			b := boot
			b.URLs = []string{url}
			l := remote.Loader{Bootstrap: b}
			e := l.Refresh(ctx, transport, now)
			state := "ok"
			switch {
			case errors.Is(e, remote.ErrUnavailable):
				state = "unavailable"
			case errors.Is(e, remote.ErrExpired):
				state = "expired"
			case errors.Is(e, remote.ErrRollback):
				state = "below_minimum"
			case e != nil:
				state = "invalid"
			case l.Last.Revision < doc.Revision:
				state = "stale"
			case l.Last.Revision > doc.Revision:
				state = "ahead"
			case l.Last.Digest() != doc.Digest():
				state = "conflict"
			case !bytes.Equal(want, l.Raw):
				state = "different_bytes"
			}
			results[i] = result{state, l.Last.Revision}
		})
	}
	wg.Wait()
	failed := 0
	for i, r := range results {
		if _, err = fmt.Fprintf(out, "mirror=%d state=%s revision=%d expected=%d\n", i+1, r.state, r.revision, doc.Revision); err != nil {
			return err
		}
		if r.state != "ok" {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d mirrors do not match this release", failed, len(results))
	}
	return nil
}

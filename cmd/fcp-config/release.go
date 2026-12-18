package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fastcat.local/platform/internal/staging"
	"fastcat.local/platform/sdk/remote"
)

var basename = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,149}$`)

func storeLink(a remote.Artifact) bool {
	return a.Format == "appstore" || a.Format == "testflight"
}

// Only process public packages in the explicit offline directory. A name in
// an unsigned template must never cause us to inspect an arbitrary local file.
func packageHash(root *os.Root, platform string, a remote.Artifact) (int64, string, error) {
	u, err := url.Parse(a.URL)
	if err != nil || u.RawPath != "" || path.Clean(u.Path) != u.Path {
		return 0, "", remote.ErrInvalid
	}
	file := path.Base(u.Path)
	if !basename.MatchString(file) || !strings.EqualFold(path.Ext(file), "."+a.Format) {
		return 0, "", remote.ErrInvalid
	}
	sub, err := root.Lstat(platform)
	if err != nil || !sub.IsDir() {
		return 0, "", errors.New("missing or unsafe platform directory")
	}
	folder, err := root.OpenRoot(platform)
	if err != nil {
		return 0, "", err
	}
	defer folder.Close()
	before, err := folder.Lstat(file)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > 8<<30 {
		return 0, "", errors.New("missing, empty or unsafe local package")
	}
	f, err := folder.Open(file)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, before.Size()+1))
	if err != nil {
		return 0, "", err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(after, before) || after.ModTime() != before.ModTime() || n != before.Size() || n != after.Size() {
		return 0, "", errors.New("package changed during hash")
	}
	return n, fmt.Sprintf("%x", h.Sum(nil)), nil
}

func prepare(boot remote.Bootstrap, doc *remote.Document, dir string, now time.Time) error {
	if doc.Deployment != boot.Deployment || doc.Revision < boot.Minimum || !doc.Fresh(now) || len(doc.Releases) == 0 {
		return remote.ErrInvalid
	}
	// Fill only calculated fields so a template can omit size and digest.
	for _, v := range doc.Releases {
		for j, a := range v.Artifacts {
			if !storeLink(a) {
				v.Artifacts[j].Size = 1
				v.Artifacts[j].SHA256 = strings.Repeat("0", 64)
			}
		}
	}
	if err := doc.Validate(); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return errors.New("provide the package directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	used := map[string]bool{}
	for _, v := range doc.Releases {
		for j, a := range v.Artifacts {
			if storeLink(a) {
				continue
			}
			name := v.Platform + "/" + strings.ToLower(path.Base(a.URL))
			if used[a.URL] || used[name] {
				return fmt.Errorf("duplicate package for %s/%s", v.Platform, a.Arch)
			}
			used[a.URL] = true
			used[name] = true
			size, sum, err := packageHash(root, v.Platform, a)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", v.Platform, a.Arch, err)
			}
			v.Artifacts[j].Size = size
			v.Artifacts[j].SHA256 = sum
		}
	}
	return doc.Validate()
}

// Rollout always starts with the signed prior policy. Lowering the mandatory
// baseline is a separate deliberate edit, never a side effect of reducing %.
func rollout(boot remote.Bootstrap, raw []byte, platform, fraction string, now time.Time) (remote.Document, error) {
	bp, err := strconv.Atoi(fraction)
	if err != nil || bp < 0 || bp > 10000 || strconv.Itoa(bp) != fraction {
		return remote.Document{}, errors.New("expected 0-10000 basis points")
	}
	if _, err := boot.Verify(raw, now); err != nil {
		return remote.Document{}, err
	}
	d, err := nextDraft(boot, raw, now)
	if err != nil {
		return remote.Document{}, err
	}
	for i, v := range d.Releases {
		if v.Platform != platform {
			continue
		}
		if v.RequiredBelow > 0 && bp != 10000 {
			return remote.Document{}, errors.New("mandatory release needs 10000 basis points")
		}
		if bp == v.Rollout {
			return remote.Document{}, errors.New("unchanged audience")
		}
		d.Releases[i].Rollout = bp
		return d, d.Validate()
	}
	return remote.Document{}, errors.New("no release for that platform")
}

// No download starts until the exact signed document has been verified.
func checkArtifacts(ctx context.Context, boot remote.Bootstrap, raw []byte, transport http.RoundTripper, out io.Writer) error {
	d, err := boot.Verify(raw, time.Now())
	if err != nil {
		return err
	}
	if len(d.Releases) == 0 {
		return errors.New("no releases")
	}
	if transport == nil {
		tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}, ResponseHeaderTimeout: 30 * time.Second}
		defer tr.CloseIdleConnections()
		transport = tr
	}
	failures := 0
	for _, v := range d.Releases {
		for _, a := range v.Artifacts {
			if err := ctx.Err(); err != nil {
				return err
			}
			state := "store-link-only"
			if !storeLink(a) {
				state = "ok"
				attempt, cancel := context.WithTimeout(ctx, 20*time.Minute)
				e := staging.VerifyRemote(attempt, remote.Update{Build: v.Build, Artifact: a}, transport)
				cancel()
				if e != nil {
					failures++
					state = "failed"
					var f staging.Failure
					if errors.As(e, &f) {
						state = f.Reason
						if f.Status > 0 {
							state += fmt.Sprintf("-%d", f.Status)
						}
					}
				}
			}
			if _, err := fmt.Fprintf(out, "revision=%d platform=%s arch=%s build=%d state=%s\n", d.Revision, v.Platform, a.Arch, v.Build, state); err != nil {
				return err
			}
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d package checks failed", failures)
	}
	if !d.Fresh(time.Now()) {
		return remote.ErrExpired
	}
	return nil
}

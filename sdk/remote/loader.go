package remote

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"runtime"
	"time"
)

type Target struct {
	Platform string `json:"platform"`
	Build    int64  `json:"build"`
	Version  string `json:"version"`
	Arch     string `json:"arch,omitempty"`
}

func Host(platform, ver string, build int64) Target {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64", "arm": "armv7"}[runtime.GOARCH]
	if platform == "ios" || platform == "tvos" || platform == "macos-store" {
		arch = "universal"
	}
	return Target{platform, build, ver, arch}
}
func (t Target) Valid() bool {
	return t.Build > 0 && version.MatchString(t.Version) && supported(t.Platform, t.Arch)
}

type Update struct {
	Prompt       *PromptPolicy  `json:"prompt,omitempty"`
	Installation string         `json:"installation,omitempty"` // Computed only in the native engine.
	Desktop      *DesktopPolicy `json:"desktop,omitempty"`
	Proof        *DesktopProof  `json:"proof,omitempty"`
	Version      string         `json:"version"`
	Build        int64          `json:"build"`
	Required     bool           `json:"required"`
	Notes        string         `json:"notes"`
	Artifact     Artifact       `json:"artifact"`
}

func (d Document) Check(t Target, device string) *Update {
	if !t.Valid() {
		return nil
	}
	for _, v := range d.Releases {
		if t.Platform != v.Platform || v.Build <= t.Build {
			continue
		}
		sum := sha256.Sum256([]byte(d.Deployment + "\x00" + v.Platform + "\x00" + device))
		if int(binary.BigEndian.Uint32(sum[:4])%10000) >= v.Rollout {
			continue
		}
		var use Artifact
		for _, a := range v.Artifacts {
			if a.Arch == "universal" {
				use = a
			}
			if a.Arch == t.Arch {
				use = a
				break
			}
		}
		if use.Arch != "" {
			u := &Update{Version: v.Version, Build: v.Build, Required: t.Build < v.RequiredBelow, Notes: v.Notes, Artifact: use, Desktop: v.Desktop, Prompt: v.Prompt}
			if p, ok := v.Proofs[use.Arch]; ok {
				u.Proof = &p
			}
			return u
		}
	}
	return nil
}

// Loader is owned by one engine and serialized by the host. Last is always signed.
// A valid but expired document is a rollback floor, never a usable offline policy.
type Loader struct {
	Bootstrap Bootstrap
	Last      Document
	Raw       []byte
	Checked   time.Time
	Source    string
}

func (l *Loader) Restore(cache []byte, now time.Time) bool {
	d, e := l.Bootstrap.authenticate(cache)
	if e != nil || d.Revision < l.Last.Revision || d.Revision == l.Last.Revision && d.Digest() != l.Last.Digest() {
		return false
	}
	l.Last = d
	l.Raw = append([]byte(nil), cache...)
	l.Source = "cache"
	return d.Fresh(now)
}
func (l *Loader) Due(now time.Time) bool {
	age := now.Sub(l.Checked)
	return l.Checked.IsZero() || age < 0 || age >= 5*time.Minute || !l.Last.Fresh(now) ||
		(age >= 15*time.Second && now.Unix()+60 >= l.Last.Expires)
}
func (l *Loader) Refresh(ctx context.Context, transport http.RoundTripper, now time.Time) error {
	b := l.Bootstrap
	if e := b.Validate(); e != nil {
		return e
	}
	cl := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	type reply struct {
		d   Document
		raw []byte
		e   error
	}
	out := make(chan reply, len(b.URLs))
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, u := range b.URLs {
		go func() {
			req, e := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if e != nil {
				out <- reply{e: ErrInvalid}
				return
			}
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Cache-Control", "no-cache")
			r, e := cl.Do(req)
			if e != nil {
				out <- reply{e: ErrUnavailable}
				return
			}
			defer r.Body.Close()
			if r.StatusCode != http.StatusOK {
				out <- reply{e: ErrUnavailable}
				return
			}
			if r.ContentLength > MaxSize {
				out <- reply{e: ErrInvalid}
				return
			}
			data, e := io.ReadAll(io.LimitReader(r.Body, MaxSize+1))
			if e != nil || len(data) > MaxSize {
				out <- reply{e: ErrInvalid}
				return
			}
			d, e := b.Verify(data, now)
			out <- reply{d, data, e}
		}()
	}
	var best reply
	reason := ErrUnavailable
	conflict := false
	for range b.URLs {
		x := <-out
		if x.e != nil {
			if errors.Is(reason, ErrUnavailable) {
				reason = x.e
			}
			continue
		}
		if x.d.Revision < l.Last.Revision {
			reason = ErrRollback
			continue
		}
		if x.d.Revision > best.d.Revision {
			best = x
			conflict = false
		}
		if x.d.Revision == best.d.Revision && x.d.Digest() != best.d.Digest() {
			conflict = true
		}
	}
	if best.raw == nil {
		return reason
	}
	if conflict || best.d.Revision == l.Last.Revision && best.d.Digest() != l.Last.Digest() {
		return ErrConflict
	}
	l.Last = best.d
	l.Raw = best.raw
	l.Source = "online"
	l.Checked = now
	return nil
}

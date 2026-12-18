// Package staging caches a single release chosen by the signed configuration.
// It never launches packages and has no access to session or payment credentials.
package staging

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fastcat.local/platform/sdk/remote"
)

type Failure struct {
	Reason string
	Status int
}

func (f Failure) Error() string { return f.Reason }

var (
	Storage      = Failure{Reason: "storage"}
	Digest       = Failure{Reason: "digest"}
	Size         = Failure{Reason: "size"}
	Network      = Failure{Reason: "network"}
	rejected     = Failure{Reason: "invalid"}
	tempName     = regexp.MustCompile("^\\.partial-[0-9]+$")
	transferName = regexp.MustCompile(`^FastCat-[1-9][0-9]*-[a-f0-9]{64}\.(?:apk|pkg|dmg|msi|exe|deb|rpm|appimage)(?:\.part)?$`)
)

func Name(u remote.Update) (string, error) {
	a := u.Artifact
	link, e := url.Parse(a.URL)
	name := fmt.Sprintf("FastCat-%d-%s.%s", u.Build, a.SHA256, a.Format)
	if e != nil || link.Scheme != "https" || link.Hostname() == "" || link.User != nil || link.RawQuery != "" || link.Fragment != "" || a.Size < 1 || a.Size > 8<<30 || !transferName.MatchString(name) || strings.HasSuffix(name, ".part") {
		return "", rejected
	}
	return name, nil
}

// Never write through a previously downloaded file, link or installer.
// A valid partial file can be copied into an exclusively-created temporary file.
func existing(path string, max int64, onlyFull bool) (*os.File, int64) {
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > max || onlyFull && info.Size() != max {
		return nil, 0
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, 0
	}
	st, e := f.Stat()
	if e != nil || !os.SameFile(info, st) || info.Size() != st.Size() {
		f.Close()
		return nil, 0
	}
	return f, info.Size()
}

type ctxReader struct {
	ctx context.Context
	src io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}
func Check(ctx context.Context, dir string, u remote.Update) (string, error) {
	name, e := Name(u)
	if e != nil || !filepath.IsAbs(dir) {
		return "", rejected
	}
	path := filepath.Join(dir, name)
	a := u.Artifact
	f, n := existing(path, a.Size, true)
	if f == nil {
		return "", Storage
	}
	defer f.Close()
	h := sha256.New()
	copied, e := io.Copy(h, io.LimitReader(ctxReader{ctx, f}, n+1))
	if e != nil || copied != n || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return "", Digest
	}
	return path, nil
}

type attempt struct {
	a        remote.Artifact
	out      *os.File
	hash     hash.Hash
	have     int64
	progress func(int64)
}

func (d *attempt) reset() error {
	if d.out.Truncate(0) != nil {
		return Storage
	}
	if _, e := d.out.Seek(0, io.SeekStart); e != nil {
		return Storage
	}
	d.have = 0
	d.hash.Reset()
	d.progress(0)
	return nil
}
func (d *attempt) stream(ctx context.Context, c *http.Client) error {
	a := d.a
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if e != nil {
		return rejected
	}
	req.Header.Set("Accept-Encoding", "identity")
	if d.have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", d.have))
	}
	resp, e := c.Do(req)
	if e != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(e, &cert) {
			return Failure{Reason: "certificate"}
		}
		return Network
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		if d.have > 0 {
			if e = d.reset(); e != nil {
				return e
			}
		}
	case http.StatusPartialContent:
		expected := fmt.Sprintf("bytes %d-%d/%d", d.have, a.Size-1, a.Size)
		if d.have == 0 || resp.Header.Get("Content-Range") != expected {
			return Size
		}
	default:
		return Failure{"http", resp.StatusCode}
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return Size
	}
	left := a.Size - d.have
	if resp.ContentLength >= 0 && resp.ContentLength != left {
		return Size
	}
	buf := make([]byte, 64<<10)
	reader := io.LimitReader(resp.Body, left+1)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			if int64(n) > a.Size-d.have {
				return Size
			}
			if d.out != nil {
				if _, e = d.out.Write(buf[:n]); e != nil {
					return Storage
				}
			}
			d.hash.Write(buf[:n])
			d.have += int64(n)
			d.progress(d.have)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return Network
		}
	}
	if d.have != a.Size {
		return Size
	}
	if hex.EncodeToString(d.hash.Sum(nil)) != a.SHA256 {
		return Digest
	}
	return nil
}

// VerifyRemote uses the same HTTPS, size and digest checks as a single
// fresh client request. It never stages or executes the retrieved bytes.
func VerifyRemote(ctx context.Context, u remote.Update, transport http.RoundTripper) error {
	if _, e := Name(u); e != nil {
		return e
	}
	d := attempt{a: u.Artifact, hash: sha256.New(), progress: func(int64) {}}
	return d.stream(ctx, &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}

func Fetch(ctx context.Context, dir string, u remote.Update, transport http.RoundTripper, progress func(int64)) (string, error) {
	name, e := Name(u)
	if e != nil || !filepath.IsAbs(dir) {
		return "", rejected
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", Storage
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() {
		return "", Storage
	}
	if progress == nil {
		progress = func(int64) {}
	}
	path := filepath.Join(dir, name)
	partial := path + ".part"
	// Only manage our exact file shape inside the private staging directory.
	if items, e := os.ReadDir(dir); e == nil {
		for _, it := range items {
			if strings.HasPrefix(it.Name(), ".partial-") && it.Type().IsRegular() {
				if info, err := it.Info(); err == nil && info.ModTime().Before(time.Now().Add(-24*time.Hour)) && tempName.MatchString(it.Name()) {
					_ = os.Remove(filepath.Join(dir, it.Name()))
				}
				continue
			}
			if it.Name() != name && it.Name() != name+".part" && transferName.MatchString(it.Name()) && it.Type().IsRegular() {
				_ = os.Remove(filepath.Join(dir, it.Name()))
			}
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if _, err := Check(ctx, dir, u); err == nil {
		progress(u.Artifact.Size)
		return path, nil
	}
	tmp, e := os.CreateTemp(dir, ".partial-*")
	if e != nil {
		return "", Storage
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	d := attempt{a: u.Artifact, out: tmp, hash: sha256.New(), progress: progress}
	if prior, n := existing(partial, d.a.Size-1, false); prior != nil {
		copied, err := io.CopyN(io.MultiWriter(tmp, d.hash), ctxReader{ctx, prior}, n)
		prior.Close()
		if err != nil || copied != n {
			return "", Storage
		}
		d.have = n
		progress(n)
	}
	// This HTTP client has no cookie jar, sessions or device signing handler.
	c := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for round := 0; round < 2; round++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		resumed := d.have > 0
		e = d.stream(ctx, c)
		if e == nil {
			break
		}
		if round == 1 || ctx.Err() != nil {
			break
		}
		if resumed && (e == Size || e == Digest || e == (Failure{"http", 416})) {
			_ = os.Remove(partial)
			if err := d.reset(); err != nil {
				return "", err
			}
			continue
		}
		if e != Network || d.have == d.a.Size {
			break
		}
	}
	if e != nil || ctx.Err() != nil {
		if (e == Network || e == Size || ctx.Err() != nil) && d.have > 0 && d.have < d.a.Size {
			if tmp.Sync() == nil && tmp.Close() == nil {
				_ = os.Rename(tmp.Name(), partial)
			}
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", e
	}
	if tmp.Sync() != nil || tmp.Close() != nil || os.Rename(tmp.Name(), path) != nil {
		return "", Storage
	}
	_ = os.Remove(partial)
	return path, nil
}

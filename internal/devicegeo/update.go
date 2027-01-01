package devicegeo

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

var generation = regexp.MustCompile("^dbip-[0-9]{4}-(0[1-9]|1[0-2])$")
var downloads = &http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Only fixed, public monthly files are fetched. Leave the working pair open
// until both streams have passed gzip CRC, size, family and lookup checks.
func download(ctx context.Context, client *http.Client, stage, kind, month string) error {
	u := "https://download.db-ip.com/free/dbip-" + kind + "-lite-" + month + ".mmdb.gz"
	req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return e
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, e := client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("database unavailable")
	}
	zr, e := gzip.NewReader(io.LimitReader(res.Body, 196<<20))
	if e != nil {
		return e
	}
	defer zr.Close()
	f, e := os.OpenFile(filepath.Join(stage, kind+".mmdb"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	n, e := io.Copy(f, io.LimitReader(zr, (384<<20)+1))
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e == nil && (n == 0 || n > 384<<20) {
		return errors.New("unexpected database size")
	}
	return e
}
func (s *Store) install(ctx context.Context, client *http.Client, dir, month string) error {
	name := "dbip-" + month
	if !generation.MatchString(name) {
		return errors.New("invalid database edition")
	}
	stage, e := os.MkdirTemp(dir, ".updating-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	for _, kind := range []string{"city", "asn"} {
		if e = download(ctx, client, stage, kind, month); e != nil {
			return e
		}
	}
	db, e := open(stage)
	if e != nil {
		return e
	}
	test := Store{db: db}
	for _, ip := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if p, ok := test.Lookup(netip.MustParseAddr(ip)); !ok || p.Country == "" || p.ISP == "" {
			db.close()
			return errors.New("database sample failed")
		}
	}
	if e = publish(stage, filepath.Join(dir, name)); e != nil {
		db.close()
		return e
	}
	s.switchTo(db, name)
	return nil
}

// A partial generation (for example after a disk failure) must not
// permanently veto a verified replacement. Never remove unrelated files.
func publish(stage, dest string) error {
	err := os.Rename(stage, dest)
	if err == nil {
		return nil
	}
	info, e := os.Lstat(dest)
	if e != nil || !info.IsDir() {
		return err
	}
	if db, e := open(dest); e == nil {
		db.close()
		// Another server has already completed this month's installation.
		return nil
	}
	files, e := os.ReadDir(dest)
	if e != nil {
		return err
	}
	for _, file := range files {
		if !file.Type().IsRegular() || (file.Name() != "city.mmdb" && file.Name() != "asn.mmdb") {
			return err
		}
	}
	quarantine, e := os.MkdirTemp(filepath.Dir(dest), ".repair-")
	if e != nil {
		return e
	}
	defer os.Remove(quarantine)
	previous := filepath.Join(quarantine, "old")
	if e = os.Rename(dest, previous); e != nil {
		return e
	}
	if e = os.Rename(stage, dest); e != nil {
		_ = os.Rename(previous, dest)
		return e
	}
	removeGeneration(previous)
	return nil
}
func removeGeneration(dir string) {
	// No recursive removal. These two files are owned by the updater.
	if info, e := os.Lstat(dir); e == nil && info.IsDir() {
		_ = os.Remove(filepath.Join(dir, "city.mmdb"))
		_ = os.Remove(filepath.Join(dir, "asn.mmdb"))
		_ = os.Remove(dir)
	}
}

func (s *Store) refresh(ctx context.Context, client *http.Client, dir string, now time.Time) error {
	files, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	var names []string
	for _, f := range files {
		if f.IsDir() && generation.MatchString(f.Name()) {
			names = append(names, f.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		if name <= s.Revision() {
			break
		}
		if db, e := open(filepath.Join(dir, name)); e == nil {
			s.switchTo(db, name)
			break
		}
	}
	month := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	if s.Revision() >= "dbip-"+month.Format("2006-01") {
		return nil
	}
	previous := s.Revision()
	e = s.install(ctx, client, dir, month.Format("2006-01"))
	if e != nil && s.Revision() == "" && ctx.Err() == nil {
		// The first day of a month can precede publication.
		e = s.install(ctx, client, dir, month.AddDate(0, -1, 0).Format("2006-01"))
	}
	if e == nil && previous != "" {
		for _, name := range names {
			if name < previous {
				removeGeneration(filepath.Join(dir, name))
			}
		}
	}
	return e
}
func (s *Store) Run(ctx context.Context, dir string, auto bool) {
	defer s.Close()
	timer := time.NewTicker(12 * time.Hour)
	defer timer.Stop()
	for {
		var e error
		if auto {
			if e = os.MkdirAll(dir, 0700); e == nil {
				e = s.refresh(ctx, downloads, dir, time.Now())
			}
		} else {
			var db pair
			if db, e = open(dir); e == nil {
				s.switchTo(db, "local")
			}
		}
		if e != nil && ctx.Err() == nil {
			log.Print("device network database refresh failed, keeping last available edition")
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

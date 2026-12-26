// Package sysproxy owns an explicit, reversible lease on the user's HTTP
// settings. No supplied command, URL, proxy password or PAC goes in the log.
package sysproxy

import (
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
)

var (
	ErrConflict    = errors.New("existing proxy or external settings change")
	ErrUnavailable = errors.New("system proxy unavailable")
)

type state map[string]string
type driver interface {
	primary() (string, error)
	read(scope string) (state, error)
	// sequence derives all intermediate snapshots from a validated inactive
	// state. Never replay arbitrary keys or enable an arbitrary destination.
	sequence(before state, port int) ([]state, error)
	change(scope string, from, to state) error
}

type record struct {
	Scope  string
	Before state
	Port   int
}

type Lease struct {
	path string
	os   driver
	lock *os.File
}

func Desktop() *Lease {
	dir, e := os.UserConfigDir()
	if e != nil {
		return &Lease{}
	}
	return &Lease{path: filepath.Join(dir, "FastCat", "proxy-v1.json"), os: native{}}
}

func (l *Lease) own() error {
	if l.path == "" || l.os == nil {
		return ErrUnavailable
	}
	if l.lock != nil {
		return ErrConflict
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if lockFile(f) != nil {
		f.Close()
		return ErrConflict
	}
	l.lock = f
	return nil
}
func (l *Lease) release() {
	if l.lock != nil {
		l.lock.Close()
		l.lock = nil
	}
}
func (l *Lease) Active() bool { return l.lock != nil }

// Recover is run only on a normal desktop launch. A live instance has a
// process lock so another window cannot disconnect it.
func (l *Lease) Recover() error {
	if l.path == "" {
		return ErrUnavailable
	}
	if _, err := os.Stat(l.path); os.IsNotExist(err) {
		return nil
	}
	if e := l.own(); e != nil {
		return e
	}
	defer l.release()
	return l.undo()
}

func (l *Lease) undo() error {
	f, e := os.Open(l.path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	var r record
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Size() > 16384 || json.NewDecoder(f).Decode(&r) != nil || r.Port < 1024 || r.Port > 65535 {
		f.Close()
		return ErrConflict
	}
	f.Close()
	seq, e := l.os.sequence(r.Before, r.Port)
	if e != nil {
		return e
	}
	current, e := l.os.read(r.Scope)
	if e != nil {
		return e
	}
	i := len(seq) - 1
	for i >= 0 && !maps.Equal(current, seq[i]) {
		i--
	}
	if i < 0 {
		// The user has edited the setting. Relinquish ownership permanently.
		if e := os.Remove(l.path); e != nil {
			return e
		}
		return ErrConflict
	}
	for ; i > 0; i-- {
		if e = l.os.change(r.Scope, seq[i], seq[i-1]); e != nil {
			return e
		}
	}
	return os.Remove(l.path)
}

func (l *Lease) Restore() error {
	if !l.Active() {
		return nil
	}
	defer l.release()
	return l.undo()
}
func (l *Lease) Start(addr string) (err error) {
	host, text, e := net.SplitHostPort(addr)
	port, pe := strconv.Atoi(text)
	if e != nil || host != "127.0.0.1" || pe != nil || port < 1024 || port > 65535 {
		return ErrConflict
	}
	if e = l.own(); e != nil {
		return e
	}
	defer func() {
		if err != nil {
			l.release()
		}
	}()
	if e = l.undo(); e != nil {
		return e
	}
	scope, e := l.os.primary()
	if e != nil {
		return e
	}
	before, e := l.os.read(scope)
	if e != nil {
		return e
	}
	seq, e := l.os.sequence(before, port)
	if e != nil {
		return e
	}
	file, e := os.CreateTemp(filepath.Dir(l.path), ".proxy-*")
	if e != nil {
		return e
	}
	defer os.Remove(file.Name())
	e = json.NewEncoder(file).Encode(record{scope, before, port})
	if e == nil {
		e = file.Sync()
	}
	if closeErr := file.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if e = os.Rename(file.Name(), l.path); e != nil {
		return e
	}
	for i := 1; i < len(seq); i++ {
		if e = l.os.change(scope, seq[i-1], seq[i]); e != nil {
			return errors.Join(e, l.undo())
		}
	}
	got, e := l.os.read(scope)
	if e != nil || !maps.Equal(got, seq[len(seq)-1]) {
		return errors.Join(ErrUnavailable, e, l.undo())
	}
	return nil
}

func sequence(before state, target state, order ...string) []state {
	result := []state{before}
	for _, k := range order {
		if before[k] == target[k] {
			continue
		}
		next := maps.Clone(result[len(result)-1])
		next[k] = target[k]
		result = append(result, next)
	}
	return result
}

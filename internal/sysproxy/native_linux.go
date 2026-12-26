//go:build linux && !android

package sysproxy

import (
	"context"
	"maps"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type native struct{}

const schema = "org.gnome.system.proxy"

func (native) primary() (string, error) { return schema, nil }
func settings(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, "/usr/bin/gsettings", args...).Output()
	if e != nil {
		return "", ErrUnavailable
	}
	return strings.TrimSpace(string(b)), nil
}

var fields = []string{"http.host", "http.port", "https.host", "https.port", "mode"}

func (native) read(scope string) (state, error) {
	if scope != schema {
		return nil, ErrConflict
	}
	auth, e := settings("get", schema+".http", "use-authentication")
	if e != nil || auth != "false" {
		return nil, ErrUnavailable
	}
	s := state{}
	for _, field := range fields {
		prefix, key, _ := strings.Cut(field, ".")
		if key == "" {
			key = prefix
			prefix = ""
		} else {
			prefix = "." + prefix
		}
		v, e := settings("get", schema+prefix, key)
		if e != nil {
			return nil, e
		}
		s[field] = v
	}
	return s, nil
}
func (native) sequence(s state, port int) ([]state, error) {
	if len(s) != len(fields) || s["mode"] != "'none'" {
		return nil, ErrConflict
	}
	for _, proto := range []string{"http.", "https."} {
		val := s[proto+"host"]
		if len(val) < 2 || len(val) > 258 || val[0] != '\'' || val[len(val)-1] != '\'' || strings.ContainsAny(val[1:len(val)-1], "@/\\\x00\r\n'") {
			return nil, ErrConflict
		}
		n, e := strconv.Atoi(s[proto+"port"])
		if e != nil || n < 0 || n > 65535 {
			return nil, ErrConflict
		}
	}
	p := strconv.Itoa(port)
	return sequence(s, state{"mode": "'manual'", "http.host": "'127.0.0.1'", "http.port": p, "https.host": "'127.0.0.1'", "https.port": p}, fields...), nil
}
func (d native) change(scope string, from, to state) error {
	have, e := d.read(scope)
	if e != nil {
		return e
	}
	if !maps.Equal(have, from) {
		return ErrConflict
	}
	for _, field := range fields {
		if from[field] == to[field] {
			continue
		}
		prefix, key, _ := strings.Cut(field, ".")
		if key == "" {
			key = prefix
			prefix = ""
		} else {
			prefix = "." + prefix
		}
		_, e = settings("set", schema+prefix, key, to[field])
		return e
	}
	return nil
}

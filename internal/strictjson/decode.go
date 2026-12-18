// Package strictjson checks bounded, canonical JSON contracts.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

var ErrInvalid = errors.New("unexpected JSON structure")

// Decode checks the exact set of keys (including case and duplicate members)
// while allowing any JSON field order and formatting.
func Decode(raw []byte, dest any, limit int) error {
	if len(raw) == 0 || len(raw) > limit || !utf8.Valid(raw) {
		return ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	b, e := json.Marshal(dest)
	if e != nil {
		return ErrInvalid
	}
	var source, target any
	for i, v := range [][]byte{raw, b} {
		val, e := Value(v, max(len(v), limit))
		if e != nil {
			return ErrInvalid
		}
		if i == 0 {
			source = val
		} else {
			target = val
		}
	}
	a, _ := json.Marshal(source)
	z, _ := json.Marshal(target)
	if !bytes.Equal(a, z) {
		return ErrInvalid
	}
	return nil
}

// Value validates records with an externally checked content digest.
func Value(raw []byte, limit int) (any, error) {
	if len(raw) == 0 || len(raw) > limit || !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	val, e := readJSON(d, 0)
	if e != nil || d.Decode(new(any)) != io.EOF {
		return nil, ErrInvalid
	}
	return val, nil
}
func readJSON(d *json.Decoder, depth int) (any, error) {
	if depth > 12 {
		return nil, ErrInvalid
	}
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := map[string]any{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			s, ok := k.(string)
			if !ok {
				return nil, ErrInvalid
			}
			if _, has := m[s]; has {
				return nil, ErrInvalid
			}
			m[s], e = readJSON(d, depth+1)
			if e != nil {
				return nil, e
			}
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := readJSON(d, depth+1)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, e = d.Token()
		return a, e
	}
	return t, nil
}

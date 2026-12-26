package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"unsafe"
)

type dpapi string

func platformVault(dir string) vault { return dpapi(filepath.Join(dir, "identity.bin")) }
func protect(b []byte, seal bool) ([]byte, error) {
	if len(b) == 0 || len(b) > 65536 {
		return nil, errVault
	}
	input := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	var e error
	if seal {
		e = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		e = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if e != nil {
		return nil, errVault
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	raw := unsafe.Slice(out.Data, int(out.Size))
	defer clear(raw)
	return bytes.Clone(raw), nil
}
func (d dpapi) Load() (secrets, error) {
	raw, e := os.ReadFile(string(d))
	if errors.Is(e, os.ErrNotExist) {
		return secrets{}, nil
	}
	if e != nil {
		return secrets{}, errVault
	}
	b, e := protect(raw, false)
	if e != nil {
		return secrets{}, errVault
	}
	defer clear(b)
	var s secrets
	e = json.Unmarshal(b, &s)
	if e != nil || len(s.Device) != 32 {
		return secrets{}, errVault
	}
	return s, nil
}
func (d dpapi) Save(s secrets) error {
	b, _ := json.Marshal(s)
	defer clear(b)
	out, e := protect(b, true)
	if e != nil {
		return e
	}
	return atomicFile(string(d), out)
}

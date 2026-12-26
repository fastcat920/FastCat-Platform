//go:build darwin && cgo && !ios && !macvpn

package sysproxy

/*
#cgo LDFLAGS: -framework Foundation -framework SystemConfiguration -framework Security
#include <stdlib.h>
char *fcpService(void);
char *fcpProxy(const char *scope, const char *from, const char *to);
*/
import "C"

import (
	"encoding/json"
	"maps"
	"strconv"
	"strings"
	"unsafe"
)

type native struct{}

func (native) primary() (string, error) {
	service := C.fcpService()
	if service == nil {
		return "", ErrUnavailable
	}
	defer C.free(unsafe.Pointer(service))
	return C.GoString(service), nil
}
func macProxy(scope string, from, to state) (state, error) {
	if len(scope) > 128 || scope == "" || strings.ContainsRune(scope, 0) {
		return nil, ErrConflict
	}
	s := C.CString(scope)
	defer C.free(unsafe.Pointer(s))
	raw, _ := json.Marshal(from)
	a := C.CString(string(raw))
	defer C.free(unsafe.Pointer(a))
	raw, _ = json.Marshal(to)
	b := C.CString(string(raw))
	defer C.free(unsafe.Pointer(b))
	result := C.fcpProxy(s, a, b)
	if result == nil {
		return nil, ErrUnavailable
	}
	defer C.free(unsafe.Pointer(result))
	var out state
	if json.Unmarshal([]byte(C.GoString(result)), &out) != nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

func (native) read(scope string) (state, error)          { return macProxy(scope, nil, nil) }
func (native) change(scope string, from, to state) error { _, e := macProxy(scope, from, to); return e }
func (native) sequence(s state, port int) ([]state, error) {
	if len(s) != 6 {
		return nil, ErrConflict
	}
	after := maps.Clone(s)
	for _, p := range []string{"HTTP", "HTTPS"} {
		enabled, eOK := s[p+"Enable"]
		host, hOK := s[p+"Proxy"]
		num, nOK := s[p+"Port"]
		if !eOK || !hOK || !nOK || (enabled != "-" && enabled != "0") ||
			(host != "-" && (!strings.HasPrefix(host, "+") || len(host) > 258 || strings.ContainsAny(host, "@/\\\x00\r\n"))) {
			return nil, ErrConflict
		}
		if n, e := strconv.Atoi(num); num != "-" && (e != nil || n < 0 || n > 65535) {
			return nil, ErrConflict
		}
		after[p+"Enable"] = "1"
		after[p+"Proxy"] = "+127.0.0.1"
		after[p+"Port"] = strconv.Itoa(port)
	}
	return []state{s, after}, nil
}

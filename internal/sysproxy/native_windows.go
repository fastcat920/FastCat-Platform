package sysproxy

import (
	"errors"
	"maps"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type native struct{}

func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

const path = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

func (native) primary() (string, error) { return "current-user", nil }
func (native) read(scope string) (state, error) {
	if scope != "current-user" {
		return nil, ErrConflict
	}
	k, e := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if e != nil {
		return nil, e
	}
	defer k.Close()
	if pac, _, e := k.GetStringValue("AutoConfigURL"); pac != "" || (e != nil && !errors.Is(e, registry.ErrNotExist)) {
		return nil, ErrConflict
	}
	s := state{"enable": "", "server": "-"}
	if on, kind, e := k.GetIntegerValue("ProxyEnable"); e == nil && kind == registry.DWORD {
		s["enable"] = strconv.FormatUint(on, 10)
	} else if !errors.Is(e, registry.ErrNotExist) {
		return nil, ErrConflict
	}
	if value, kind, e := k.GetStringValue("ProxyServer"); e == nil && kind == registry.SZ {
		s["server"] = "+" + value
	} else if !errors.Is(e, registry.ErrNotExist) {
		return nil, ErrConflict
	}
	return s, nil
}
func (native) sequence(before state, port int) ([]state, error) {
	value := before["server"]
	if _, ok := before["enable"]; !ok || len(before) != 2 || (before["enable"] != "" && before["enable"] != "0") ||
		(value != "-" && !strings.HasPrefix(value, "+")) || strings.ContainsAny(value, "@/\\\x00\r\n") || len(value) > 1024 {
		return nil, ErrConflict
	}
	dest := "127.0.0.1:" + strconv.Itoa(port)
	return sequence(before, state{"server": "+http=" + dest + ";https=" + dest, "enable": "1"}, "server", "enable"), nil
}

var notify = windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")

func (d native) change(scope string, from, to state) error {
	have, e := d.read(scope)
	if e != nil {
		return e
	}
	if !maps.Equal(have, from) {
		return ErrConflict
	}
	k, e := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	if to["enable"] != from["enable"] {
		if to["enable"] == "" {
			e = k.DeleteValue("ProxyEnable")
		} else {
			n, _ := strconv.Atoi(to["enable"])
			e = k.SetDWordValue("ProxyEnable", uint32(n))
		}
	} else {
		if to["server"] == "-" {
			e = k.DeleteValue("ProxyServer")
		} else {
			e = k.SetStringValue("ProxyServer", to["server"][1:])
		}
	}
	if e != nil {
		return e
	}
	for _, flag := range []uintptr{39, 37} {
		if r, _, err := notify.Call(0, flag, 0, 0); r == 0 {
			return err
		}
	}
	return nil
}

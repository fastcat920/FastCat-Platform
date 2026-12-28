package main

import (
	"errors"
	"golang.org/x/sys/windows/registry"
	"os"
)

func loginItem(enable *bool) (bool, error) {
	const name = "FastCat-Platform"
	const run = `Software\Microsoft\Windows\CurrentVersion\Run`
	if enable == nil {
		k, e := registry.OpenKey(registry.CURRENT_USER, run, registry.QUERY_VALUE)
		if errors.Is(e, registry.ErrNotExist) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		defer k.Close()
		_, _, e = k.GetStringValue(name)
		if errors.Is(e, registry.ErrNotExist) {
			return false, nil
		}
		return e == nil, e
	}
	k, _, e := registry.CreateKey(registry.CURRENT_USER, run, registry.SET_VALUE)
	if e != nil {
		return false, e
	}
	defer k.Close()
	if !*enable {
		return false, k.DeleteValue(name)
	}
	path, e := os.Executable()
	if e != nil {
		return false, e
	}
	return true, k.SetStringValue(name, "\""+path+"\"")
}

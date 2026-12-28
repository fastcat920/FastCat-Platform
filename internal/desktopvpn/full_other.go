//go:build (!windows && !linux) || android

package desktopvpn

import "io"

func openFull() (io.ReadWriteCloser, error) { return nil, ErrUnavailable }

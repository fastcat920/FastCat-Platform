//go:build (!windows && !linux) || android

package desktopvpn

import "io"

func openAdapter() (io.ReadWriteCloser, error) { return nil, ErrUnavailable }

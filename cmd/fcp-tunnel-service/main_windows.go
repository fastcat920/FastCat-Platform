package main

import (
	"fastcat.local/platform/internal/desktopvpn"
	"os"
)

func main() {
	if desktopvpn.RunService() != nil {
		os.Exit(1)
	}
}

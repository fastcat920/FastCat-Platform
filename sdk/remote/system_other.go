//go:build (!linux && !darwin && !windows) || ios || android

package remote

func SystemVersion() string { return "" }

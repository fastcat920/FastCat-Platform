//go:build !windows && (!linux || android)

package main

import "errors"

func loginItem(*bool) (bool, error) { return false, errVault }

func platformVault(string) vault { return nil }
func runWindow(*app) error       { return errors.New("Use the local SwiftUI or Kotlin build target") }
func openLink(string) error      { return errors.New("not supported") }

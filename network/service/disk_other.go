//go:build !linux

package service

func diskUsage() int { return 0 }

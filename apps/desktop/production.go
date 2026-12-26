//go:build !fcplab

package main

func prepareLab(*app) error  { return nil }
func labDrive(*window) error { return nil }

//go:build !darwin || !cgo

package main

func setStatusFanClickHandler(_ func(string)) {}

func syncStatusBarFans(_ []statusFanSpec) {}

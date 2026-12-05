//go:build !cgo

package main

func runNativeWindow(_, targetURL string) {
	_ = launchBrowser(targetURL)
}

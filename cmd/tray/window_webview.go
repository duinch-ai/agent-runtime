//go:build cgo

package main

import (
	webview "github.com/webview/webview_go"
)

func runNativeWindow(title, targetURL string) {
	w := webview.New(false)
	if w == nil {
		_ = launchBrowser(targetURL)
		return
	}
	defer w.Destroy()
	w.SetTitle(title)
	w.SetSize(1040, 680, webview.HintNone)
	w.Navigate(targetURL)
	w.Run()
}

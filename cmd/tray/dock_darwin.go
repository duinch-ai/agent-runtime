//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

void setDockVisible(bool visible) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApplication sharedApplication];
		if (visible) {
			[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		} else {
			[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
		}
		[NSApp activateIgnoringOtherApps:YES];
	});
}
*/
import "C"

func setDockIconVisible(visible bool) {
	C.setDockVisible(C.bool(visible))
}

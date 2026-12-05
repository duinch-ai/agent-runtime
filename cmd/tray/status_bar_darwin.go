//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>

extern void clearStatusFans(void);
extern void removeStatusFan(const char *cID);
extern void upsertStatusFan(const char *cID, const char *cTooltip, const void *pngBytes, int pngLen);
*/
import "C"

import (
	"sync"
	"unsafe"
)

var (
	statusFanMu   sync.Mutex
	activeFanIDs  = make(map[string]struct{})
	onFanBarClick func(string)
)

//export goOnStatusFanClick
func goOnStatusFanClick(cID *C.char) {
	if cID == nil {
		return
	}
	id := C.GoString(cID)
	statusFanMu.Lock()
	cb := onFanBarClick
	statusFanMu.Unlock()
	if cb != nil && id != "" {
		go cb(id)
	}
}

func setStatusFanClickHandler(fn func(string)) {
	statusFanMu.Lock()
	onFanBarClick = fn
	statusFanMu.Unlock()
}

func syncStatusBarFans(specs []statusFanSpec) {
	statusFanMu.Lock()
	defer statusFanMu.Unlock()

	if len(specs) == 0 {
		if len(activeFanIDs) > 0 {
			activeFanIDs = make(map[string]struct{})
			C.clearStatusFans()
		}
		return
	}

	next := make(map[string]struct{}, len(specs))
	for _, sp := range specs {
		next[sp.ID] = struct{}{}
	}
	for oldID := range activeFanIDs {
		if _, keep := next[oldID]; !keep {
			cOld := C.CString(oldID)
			C.removeStatusFan(cOld)
			C.free(unsafe.Pointer(cOld))
		}
	}
	activeFanIDs = next

	for _, sp := range specs {
		if len(sp.PNG) == 0 {
			continue
		}
		cID := C.CString(sp.ID)
		cTip := C.CString(sp.Tooltip)
		C.upsertStatusFan(cID, cTip, unsafe.Pointer(&sp.PNG[0]), C.int(len(sp.PNG)))
		C.free(unsafe.Pointer(cID))
		C.free(unsafe.Pointer(cTip))
	}
}

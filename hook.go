package main

import (
	"errors"
	"log"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"crosshare/internal/win"
)

// strangers counts real input during a test, when nobody should touch the mouse.
var strangers atomic.Int32

// startHooks sees all mouse and keyboard input before Windows acts on it.
// With acceptTest, input made by the self test counts as physical.
func startHooks(a *arbiter, acceptTest bool) error {
	ours := func(injected bool, extra uintptr) bool {
		if acceptTest && extra == win.TestTag {
			return true
		}
		if acceptTest && !injected {
			strangers.Add(1)
		}
		return !injected
	}
	res := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		win.PrioritizeThread(win.PriorityUrgent)
		var late lateness
		mouse := syscall.NewCallback(func(code, w, l uintptr) uintptr {
			if int32(code) == 0 {
				if h := win.Ptr[win.MouseHook](l); ours(h.Flags&1 != 0, h.Extra) {
					late.check(h.Time)
					if mouseEvent(a, w, h) {
						return 1
					}
				}
			}
			return win.NextHook(code, w, l)
		})
		keys := syscall.NewCallback(func(code, w, l uintptr) uintptr {
			if int32(code) == 0 {
				h := win.Ptr[win.KeyHook](l)
				// Scan 0x21D is the Ctrl that Windows adds to AltGr by itself.
				if ours(h.Flags&0x10 != 0, h.Extra) && h.Scan != 0x21D {
					e := event{down: w == win.WM_KEYDOWN || w == win.WM_SYSKEYDOWN, ext: h.Flags&1 != 0, vk: uint16(h.VK), scan: uint16(h.Scan)}
					if a.physicalKey(e) {
						return 1
					}
				}
			}
			return win.NextHook(code, w, l)
		})
		m, k := win.SetHook(win.WH_MOUSE_LL, mouse), win.SetHook(win.WH_KEYBOARD_LL, keys)
		if m == 0 || k == 0 {
			res <- errors.New("Windows nije dozvolio hvatanje miša i tastature")
			return
		}
		defer win.Unhook(m)
		defer win.Unhook(k)
		res <- nil
		win.Loop()
	}()
	return <-res
}

// lateness reports in the log when input reaches us late, which means that the
// processor is too busy. Only the hook thread uses it.
type lateness struct{ last time.Time }

func (l *lateness) check(eventTime uint32) {
	late := int32(win.TickCount() - eventTime)
	if late > 150 && late < 60_000 && time.Since(l.last) > 10*time.Second {
		l.last = time.Now()
		go log.Printf("miš je kasnio %d ms jer je procesor ovog računara preopterećen", late)
	}
}

func mouseEvent(a *arbiter, w uintptr, h *win.MouseHook) bool {
	hi := int32(int16(h.Data >> 16))
	switch w {
	case win.WM_MOUSEMOVE:
		return a.physicalMove(h.Pt)
	case win.WM_LBUTTONDOWN, win.WM_LBUTTONUP:
		return a.physicalButton(0, w == win.WM_LBUTTONDOWN, h.Pt)
	case win.WM_RBUTTONDOWN, win.WM_RBUTTONUP:
		return a.physicalButton(1, w == win.WM_RBUTTONDOWN, h.Pt)
	case win.WM_MBUTTONDOWN, win.WM_MBUTTONUP:
		return a.physicalButton(2, w == win.WM_MBUTTONDOWN, h.Pt)
	case win.WM_XBUTTONDOWN, win.WM_XBUTTONUP:
		if hi == 1 || hi == 2 {
			return a.physicalButton(uint8(2+hi), w == win.WM_XBUTTONDOWN, h.Pt)
		}
	case win.WM_MOUSEWHEEL, win.WM_MOUSEHWHEEL:
		return a.physicalWheel(hi, w == win.WM_MOUSEHWHEEL)
	}
	return false
}

package main

import (
	"runtime"
	"sync/atomic"
	"syscall"

	"crosshare/internal/win"
)

const (
	trayClass  = "CrosShareTray"
	msgTray    = win.WM_APP + 1
	msgRefresh = win.WM_APP + 2
)

// tray is the icon next to the clock: a click opens the console, a right click
// opens the menu. The icon is grey until the other computer is connected.
type tray struct {
	icon      win.Tray
	connected atomic.Bool
	on        atomic.Uintptr // the coloured icon
}

func startTray(color [3]byte, open, settings, stop func()) *tray {
	t := &tray{}
	t.on.Store(trayIcon(color))
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		off := trayIcon([3]byte{0x8a, 0x8a, 0x8a})
		look := func() (uintptr, string) {
			if t.connected.Load() {
				return t.on.Load(), "CrosShare: povezano"
			}
			return off, "CrosShare: čekam drugi računar"
		}
		restarted := win.RegisterMessage("TaskbarCreated")
		proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			switch uint32(m) {
			case msgTray:
				switch l {
				case win.WM_LBUTTONUP:
					open()
				case win.WM_RBUTTONUP:
					switch win.Menu(win.HWND(h), "&Prikaži konzolu", "Po&dešavanja", "&Zaustavi") {
					case 1:
						open()
					case 2:
						settings()
					case 3:
						stop()
					}
				}
				return 0
			case msgRefresh:
				icon, tip := look()
				t.icon.Update(icon, tip)
				return 0
			case restarted: // Explorer restarted and lost all icons
				icon, tip := look()
				t.icon.Add(icon, tip, "")
				return 0
			}
			return win.DefProc(h, m, w, l)
		})
		win.Class(trayClass, proc)
		h := win.Create(0x80, trayClass, "CrosShare", 0x80000000, 0, 0, 0, 0, 0)
		t.icon = win.Tray{Hwnd: h, Msg: msgTray}
		win.AllowMessage(h, msgTray)
		win.AllowMessage(h, restarted)
		icon, tip := look()
		t.icon.Add(icon, tip, "Radi u pozadini. Klik na ikonu otvara konzolu, desni klik podešavanja.")
		close(ready)
		win.Loop()
	}()
	<-ready
	return t
}

func (t *tray) setConnected(on bool) {
	t.connected.Store(on)
	win.Post(t.icon.Hwnd, msgRefresh, 0, 0)
}

func (t *tray) setColor(color [3]byte) {
	t.on.Store(trayIcon(color))
	win.Post(t.icon.Hwnd, msgRefresh, 0, 0)
}

// trayIcon is a white cursor on a coloured square with round corners.
func trayIcon(color [3]byte) uintptr {
	const n, radius, right, down = arrowSize, 8, 9, 2
	white := arrow([3]byte{255, 255, 255}, arrowSize)
	dst := make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			dx, dy := max(radius-x, x-(n-1-radius), 0), max(radius-y, y-(n-1-radius), 0)
			if dx*dx+dy*dy > radius*radius {
				continue
			}
			alpha := 0 // of the cursor
			if x >= right && y >= down {
				alpha = int(white[((y-down)*n+x-right)*4+3])
			}
			i := (y*n + x) * 4
			for c := range 3 {
				dst[i+c] = byte((255*alpha + int(color[2-c])*(255-alpha)) / 255)
			}
			dst[i+3] = 255
		}
	}
	return win.Icon(n, n, dst)
}

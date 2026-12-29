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

// tray is the icon next to the clock: a click opens the panel, a right click
// opens the menu. The icon is grey until the other computer is connected.
type tray struct {
	icon      win.Tray
	connected atomic.Bool
	paused    atomic.Bool
	newer     atomic.Bool    // the other computer has a newer program
	on        atomic.Uintptr // the coloured icon
	still     atomic.Uintptr // the same with the sign for a pause
}

type trayActions struct {
	console, settings, versions, stop func()
	pause                             func(on bool)
	panel                             func(near win.Point)
}

func startTray(color [3]byte, do trayActions) *tray {
	t := &tray{}
	t.on.Store(trayIcon(color, false))
	t.still.Store(trayIcon(color, true))
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		off := trayIcon([3]byte{0x8a, 0x8a, 0x8a}, false)
		look := func() (uintptr, string) {
			if t.paused.Load() {
				return t.still.Load(), "CrosShare: pauza"
			}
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
					do.panel(win.CursorPos())
				case win.NIN_BALLOONUSERCLICK:
					if t.newer.Load() {
						do.versions()
					} else {
						do.settings()
					}
				case win.WM_RBUTTONUP:
					paused := t.paused.Load()
					items := []string{"&Prikaži konzolu", "Po&dešavanja", "&Verzije", "Pa&uza: miševi ne prelaze"}
					acts := []func(){do.console, do.settings, do.versions, func() { do.pause(!paused) }}
					if paused {
						items[3] = "&Nastavi posle pauze"
					}
					if t.newer.Load() {
						items[2] = "&Verzije (ima nova)"
					}
					items, acts = append(items, "&Zaustavi"), append(acts, do.stop)
					if i := win.Menu(win.HWND(h), items...); i > 0 {
						acts[i-1]()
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
		t.icon.Add(icon, tip, "Radi u pozadini. Klikni na ikonu za verzije, podešavanja i pauzu.")
		close(ready)
		win.Loop()
	}()
	<-ready
	return t
}

func (t *tray) set(connected, paused bool) {
	t.connected.Store(connected)
	t.paused.Store(paused)
	win.Post(t.icon.Hwnd, msgRefresh, 0, 0)
}

// offer tells the person about a newer program, or takes that back when the
// version is empty.
func (t *tray) offer(version string) {
	t.newer.Store(version != "")
	if version != "" {
		t.icon.Notify(t.on.Load(), "CrosShare: ima nova verzija", "Verzija "+version+" je spremna. Klikni ovde da vidiš šta je novo.")
	}
}

func (t *tray) setColor(color [3]byte) {
	t.on.Store(trayIcon(color, false))
	t.still.Store(trayIcon(color, true))
	win.Post(t.icon.Hwnd, msgRefresh, 0, 0)
}

// trayIcon is a white cursor, or two bars for a pause, on a coloured square with
// round corners.
func trayIcon(color [3]byte, paused bool) uintptr {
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
			if paused {
				if y >= 10 && y < 30 && (x >= 11 && x < 17 || x >= 23 && x < 29) {
					alpha = 255
				}
			} else if x >= right && y >= down {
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

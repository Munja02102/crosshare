package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"

	"crosshare/internal/win"
)

// overlay draws the coloured cursors in small click-through windows.
type overlay struct {
	hwnd   win.HWND
	queued atomic.Bool

	mu   sync.Mutex
	look look
}

// look is how the two cursors are drawn on this screen.
type look struct {
	remote, local [3]byte
	remoteSize    int32 // chosen by the other person, on their computer
}

const (
	arrowSize     = 40 // the usual size, in pixels
	minCursorSize = 20
	maxCursorSize = 160
	msgNewLook    = win.WM_APP + 1
)

func startOverlay(a *arbiter, remoteColor, localColor [3]byte) *overlay {
	o := &overlay{look: look{remoteColor, localColor, arrowSize}}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		win.PrioritizeThread(win.PriorityHigh)
		var rem, loc win.HWND
		var shown [2]bool
		place := func(i int, h win.HWND, show bool, p win.Point) {
			if show {
				// topmost, keep size, do not activate, show
				win.SetPos(h, ^win.HWND(0), p.X, p.Y, 0, 0, 0x1|0x10|0x40)
			} else if shown[i] {
				win.Show(h, 0)
			}
			shown[i] = show
		}
		proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			if m == win.WM_APP {
				o.queued.Store(false)
				v := a.view()
				place(0, rem, v.showRemote, v.remotePos)
				place(1, loc, v.showLocal, v.localPos)
				return 0
			}
			if m == msgNewLook {
				o.paint(rem, loc)
				return 0
			}
			return win.DefProc(h, m, w, l)
		})
		win.Class("CrosShareCursor", proc)
		// layered, click-through, topmost, no taskbar button, never active
		const ex = 0x80000 | 0x20 | 0x8 | 0x80 | 0x08000000
		rem = win.Create(ex, "CrosShareCursor", "", 0x80000000, 0, 0, arrowSize, arrowSize, 0)
		loc = win.Create(ex, "CrosShareCursor", "", 0x80000000, 0, 0, arrowSize, arrowSize, 0)
		o.paint(rem, loc)
		o.hwnd = rem
		close(ready)
		win.Loop()
	}()
	<-ready
	return o
}

// paint gives both windows their pictures, and with them their sizes.
func (o *overlay) paint(rem, loc win.HWND) {
	o.mu.Lock()
	k := o.look
	o.mu.Unlock()
	win.SetLayered(rem, k.remoteSize, k.remoteSize, arrow(k.remote, int(k.remoteSize)))
	win.SetLayered(loc, arrowSize, arrowSize, arrow(k.local, arrowSize))
}

// change alters the look of the cursors while the program runs.
func (o *overlay) change(f func(*look)) {
	o.mu.Lock()
	f(&o.look)
	o.mu.Unlock()
	win.Post(o.hwnd, msgNewLook, 0, 0)
}

func (o *overlay) redraw() {
	if o.queued.CompareAndSwap(false, true) {
		win.Post(o.hwnd, win.WM_APP, 0, 0)
	}
}

// arrow draws a cursor with a white edge in a square picture. At the usual size
// it is larger than the normal Windows cursor, so the colour stays visible when
// both are in the same place.
func arrow(c [3]byte, size int) []byte {
	shape := [][2]float64{{0, 0}, {0, 17}, {4, 13.2}, {6.8, 19.6}, {9.6, 18.4}, {6.9, 12.2}, {12.2, 12.2}}
	k := float64(size) / arrowSize
	scale, off, border := 1.7*k, k, 1.6*k
	for i := range shape {
		shape[i][0] = shape[i][0]*scale + off
		shape[i][1] = shape[i][1]*scale + off
	}
	inside := func(x, y float64) bool {
		in := false
		for i, j := 0, len(shape)-1; i < len(shape); j, i = i, i+1 {
			a, b := shape[i], shape[j]
			if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
				in = !in
			}
		}
		return in
	}
	nearEdge := func(x, y float64) bool {
		for i := range shape {
			a, b := shape[i], shape[(i+1)%len(shape)]
			dx, dy := b[0]-a[0], b[1]-a[1]
			t := min(max(((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy), 0), 1)
			ex, ey := x-a[0]-t*dx, y-a[1]-t*dy
			if ex*ex+ey*ey < border*border {
				return true
			}
		}
		return false
	}
	out := make([]byte, size*size*4)
	for py := range size {
		for px := range size {
			var r, g, b, n int
			for s := 0; s < 16; s++ {
				x, y := float64(px)+(float64(s%4)+.5)/4, float64(py)+(float64(s/4)+.5)/4
				switch {
				case nearEdge(x, y):
					r, g, b, n = r+255, g+255, b+255, n+1
				case inside(x, y):
					r, g, b, n = r+int(c[0]), g+int(c[1]), b+int(c[2]), n+1
				}
			}
			i := (py*size + px) * 4
			out[i], out[i+1], out[i+2], out[i+3] = byte(b/16), byte(g/16), byte(r/16), byte(n*255/16)
		}
	}
	return out
}

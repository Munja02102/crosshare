package main

import (
	"fmt"
	"math"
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
	remoteSize    int32  // chosen by the other person, on their computer
	name          string // of the other person
	names         bool   // show it
}

const (
	arrowSize     = 40 // the usual size, in pixels
	minCursorSize = 20
	maxCursorSize = 160
	msgNewLook    = win.WM_APP + 1
)

var overlays atomic.Int32

func startOverlay(a *arbiter, remoteColor, localColor [3]byte) *overlay {
	o := &overlay{look: look{remote: remoteColor, local: localColor, remoteSize: arrowSize}}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		win.PrioritizeThread(win.PriorityHigh)
		var rem, loc win.HWND
		var shown [2]bool
		var rings [2]*circles
		carrying := ""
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
				if v.carrying != carrying {
					carrying = v.carrying
					o.paint(rem, loc, carrying)
				}
				place(0, rem, v.showRemote, v.remotePos)
				place(1, loc, v.showLocal, v.localPos)
				for u, c := range rings {
					c.show(v.see[u], []win.Point{v.localPos, v.remotePos}[u], o.color(user(u)))
				}
				return 0
			}
			if m == win.WM_TIMER {
				v := a.view()
				for u, c := range rings {
					if win.HWND(h) == c.hwnd {
						c.step(v.see[u], []win.Point{v.localPos, v.remotePos}[u])
					}
				}
				return 0
			}
			if m == msgNewLook {
				o.paint(rem, loc, carrying)
				return 0
			}
			return win.DefProc(h, m, w, l)
		})
		class := fmt.Sprintf("CrosShareCursor%d", overlays.Add(1)) // the tests make more than one
		win.Class(class, proc)
		// layered, click-through, topmost, no taskbar button, never active
		const ex = 0x80000 | 0x20 | 0x8 | 0x80 | 0x08000000
		rem = win.Create(ex, class, "", 0x80000000, 0, 0, arrowSize, arrowSize, 0)
		loc = win.Create(ex, class, "", 0x80000000, 0, 0, arrowSize, arrowSize, 0)
		for u := range rings { // below the arrows, and only a handle until somebody needs them
			rings[u] = newCircles(win.Create(ex, class, "", 0x80000000, 0, 0, 1, 1, 0))
		}
		o.paint(rem, loc, carrying)
		o.hwnd = rem
		close(ready)
		win.Loop()
	}()
	<-ready
	return o
}

func (o *overlay) color(u user) [3]byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	if u == local {
		return o.look.local
	}
	return o.look.remote
}

// paint gives both windows their pictures, and with them their sizes.
func (o *overlay) paint(rem, loc win.HWND, carrying string) {
	o.mu.Lock()
	k := o.look
	o.mu.Unlock()
	size := int(k.remoteSize)
	w, h, picture := size, size, arrow(k.remote, size)
	switch {
	case carrying != "":
		w, h, picture = withTag(picture, size, carrying, [3]byte{255, 255, 255}, [3]byte{20, 20, 20}, k.remote)
	case k.names && k.name != "":
		w, h, picture = withTag(picture, size, k.name, k.remote, ink(k.remote), [3]byte{255, 255, 255})
	}
	win.SetLayered(rem, int32(w), int32(h), picture)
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

// ink is black or white, whichever can be read better on the colour.
func ink(c [3]byte) [3]byte {
	if 299*int(c[0])+587*int(c[1])+114*int(c[2]) > 118_000 { // the same as in the windows
		return [3]byte{20, 20, 20}
	}
	return [3]byte{255, 255, 255}
}

// withTag puts a label with round ends under the arrow.
func withTag(arrow []byte, size int, text string, back, ink, edge [3]byte) (w, h int, out []byte) {
	tw, th, cover := win.TextMask(text, "Segoe UI", max(14, size*35/100))
	if cover == nil {
		return size, size, arrow
	}
	const border = 2
	pad := th / 2
	x0, y0 := size/2, size*80/100
	pw, ph := tw+2*pad, th+4
	w, h = max(size, x0+pw), max(size, y0+ph)
	out = make([]byte, w*h*4)
	r := float64(ph) / 2
	for y := range ph {
		for x := range pw {
			// Distance from the line in the middle of the label.
			cx, cy := float64(x)+.5, float64(y)+.5-r
			dx := max(r-cx, cx-(float64(pw)-r), 0)
			d := r - math.Sqrt(dx*dx+cy*cy)
			a := min(max(d, 0), 1)
			if a == 0 {
				continue
			}
			c := back
			mix := func(to [3]byte, part float64) {
				for i := range c {
					c[i] = byte(float64(c[i])*(1-part) + float64(to[i])*part)
				}
			}
			mix(edge, min(max(border+.5-d, 0), 1))
			if tx, ty := x-pad, y-2; tx >= 0 && tx < tw && ty >= 0 && ty < th {
				mix(ink, float64(cover[ty*tw+tx])/255)
			}
			i := ((y+y0)*w + x + x0) * 4
			for j := range 3 {
				out[i+j] = byte(float64(c[2-j]) * a)
			}
			out[i+3] = byte(255 * a)
		}
	}
	for y := range size { // the arrow lies on top
		for x := range size {
			s, i := (y*size+x)*4, (y*w+x)*4
			rest := 255 - int(arrow[s+3])
			for j := range 4 {
				out[i+j] = byte(int(arrow[s+j]) + int(out[i+j])*rest/255)
			}
		}
	}
	return w, h, out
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

package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"crosshare/internal/win"
)

// What the program draws on the screen itself looks like its windows: calm
// sheets, light or dark as Windows is, with a soft shadow.

type theme struct {
	ground, card, fill, hover, ink, soft [3]byte
	shade                                float64 // how strong the shadow is
}

var (
	lightTheme = theme{[3]byte{0xF4, 0xF5, 0xF7}, white, [3]byte{0xF1, 0xF2, 0xF5}, [3]byte{0xE5, 0xE7, 0xEC}, [3]byte{0x15, 0x17, 0x1C}, [3]byte{0x5F, 0x65, 0x70}, .20}
	darkTheme  = theme{[3]byte{0x1A, 0x1C, 0x21}, [3]byte{0x26, 0x29, 0x31}, [3]byte{0x2B, 0x2E, 0x37}, [3]byte{0x38, 0x3C, 0x47}, [3]byte{0xF3, 0xF4, 0xF7}, [3]byte{0xA2, 0xA8, 0xB4}, .45}
)

func themeNow() theme {
	if win.DarkMode() {
		return darkTheme
	}
	return lightTheme
}

const sheetMargin = 26.0 // room for the shadow, in units of 1/96 inch

// newSheet makes a picture of w by h units with a shadow around it.
func newSheet(w, h, r, k float64, t theme) *canvas {
	m := sheetMargin * k
	c := newCanvas(int((w+2*sheetMargin)*k), int((h+2*sheetMargin)*k))
	d := roundRect(m, m+5*k, w*k, h*k, r*k)
	for y := range c.h {
		for x := range c.w {
			if far := d(float64(x)+.5, float64(y)+.5); far > -6*k && far < m-5*k {
				a := 1 - max(far, 0)/(m-5*k)
				c.px[(y*c.w+x)*4+3] = byte(255 * t.shade * a * a * a)
			}
		}
	}
	c.round(m, m, w*k, h*k, r*k, t.ground)
	return c
}

const faceBody = "Segoe UI Regular"

// ---- short messages ----

// toast shows one line of text at the foot of the screen for a moment.
type toast struct {
	hwnd win.HWND
	mu   sync.Mutex
	text string
}

const (
	toastLasts = 2600 * time.Millisecond
	toastMoves = 180 * time.Millisecond
)

func startToast() *toast {
	t := &toast{}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		texts, k := texts{}, float64(win.SystemDPI())/96
		var c *canvas
		var x, y int32
		var start time.Time
		proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			switch m {
			case win.WM_APP:
				t.mu.Lock()
				s := t.text
				t.mu.Unlock()
				c = toastPicture(texts, s, k, themeNow())
				area := win.WorkArea(win.CursorPos())
				x, y = (area.Left+area.Right-int32(c.w))/2, area.Bottom-int32(c.h)-int32(14*k)
				start = time.Now()
				win.Timer(t.hwnd, 10)
			case win.WM_TIMER:
			default:
				return win.DefProc(h, m, w, l)
			}
			at := time.Since(start)
			if at > toastLasts {
				win.StopTimer(t.hwnd)
				win.Show(t.hwnd, 0)
				c = nil
				return 0
			}
			in := min(float64(at)/float64(toastMoves), 1)
			out := min(float64(toastLasts-at)/float64(toastMoves), 1)
			if in == 1 && out == 1 && m == win.WM_TIMER {
				win.Timer(t.hwnd, int((toastLasts-at-toastMoves).Milliseconds())+1) // nothing moves meanwhile
			}
			if out < 1 {
				win.Timer(t.hwnd, 10)
			}
			part := min(in, out)
			rise := (1 - part) * (1 - part)
			win.SetPos(t.hwnd, win.Topmost, x, y+int32(rise*22*k), 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
			win.SetLayered(t.hwnd, int32(c.w), int32(c.h), c.faded(1-rise))
			return 0
		})
		class := fmt.Sprintf("CrosShareToast%d", overlays.Add(1))
		win.Class(class, proc)
		// layered, click-through, topmost, no taskbar button, never active
		t.hwnd = win.Create(0x80000|0x20|0x8|0x80|0x08000000, class, "", 0x80000000, 0, 0, 1, 1, 0)
		close(ready)
		win.Loop()
	}()
	<-ready
	return t
}

func (t *toast) show(text string) {
	t.mu.Lock()
	t.text = text
	t.mu.Unlock()
	win.Post(t.hwnd, win.WM_APP, 0, 0)
}

func toastPicture(t texts, s string, k float64, th theme) *canvas {
	const size, high = 16, 46.0
	s = fit(t, s, faceText, size*k, 560*k)
	m := t.get(s, faceText, int(size*k+.5))
	wide := float64(m.w)/k + 44
	th.ground = th.ink // the other way round, so that it is seen on any ground
	c := newSheet(wide, high, 15, k, th)
	ink := white
	if th.ink[0] > 128 {
		ink = lightTheme.ink
	}
	c.text(t, (sheetMargin+wide/2)*k, (sheetMargin+high/2)*k-float64(m.h)/2, s, faceText, size*k, wide*k, .5, ink)
	return c
}

// faded returns the pixels of a picture made lighter as a whole.
func (c *canvas) faded(part float64) []byte {
	if part >= 1 {
		return c.px
	}
	f := uint32(max(part, 0) * 256)
	out := make([]byte, len(c.px))
	for i, v := range c.px {
		out[i] = byte(uint32(v) * f >> 8)
	}
	return out
}

// ---- the list of what has been copied ----

const (
	listW    = 400.0
	listRow  = 46.0
	listHead = 52.0
	listRows = 9 // as many as there are keys for
)

// copiedList opens next to somebody's mouse. It never takes the focus: the keys
// come from the arbiter, and clicks do not make it active.
type copiedList struct {
	hwnd  win.HWND
	arb   *arbiter
	past  *history
	pick  func(u user, id uint32)
	guest func() (name string, my, their [3]byte)

	open atomic.Bool
	mu   sync.Mutex
	next listOrder // for the thread of the window

	// Everything below belongs to that thread.
	u      user
	all    []copied
	chosen int
	first  int // the row at the top
	x, y   int32
	k      float64
	texts  texts
	small  map[uint32]*canvas // pictures
	opened time.Time
	drawn  *canvas
}

type listOrder struct {
	u   user
	at  win.Point
	key uint16
}

const (
	listOpen  = win.WM_APP + 1
	listKey   = win.WM_APP + 2
	listClose = win.WM_APP + 3
)

func startCopiedList(a *arbiter, past *history, pick func(u user, id uint32), look func() (string, [3]byte, [3]byte)) *copiedList {
	l := &copiedList{arb: a, past: past, pick: pick, guest: look, k: float64(win.SystemDPI()) / 96, texts: texts{}}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		proc := syscall.NewCallback(func(h, m, w, lp uintptr) uintptr {
			switch m {
			case listOpen:
				l.begin()
			case listKey:
				l.key(uint16(w))
			case listClose:
				l.close()
			case win.WM_TIMER:
				l.show()
			case win.WM_MOUSEACTIVATE:
				return 3 // the keyboard stays where it is
			case win.WM_MOUSEMOVE:
				if i := l.rowAt(win.Unpack(lp)); i >= 0 && i != l.chosen {
					l.chosen, l.drawn = i, nil
					l.show()
				}
			case win.WM_MOUSEWHEEL:
				l.move(-int(int16(w>>16)) / 120)
			case win.WM_LBUTTONUP:
				if i := l.rowAt(win.Unpack(lp)); i >= 0 {
					l.take(i)
				}
			default:
				return win.DefProc(h, m, w, lp)
			}
			return 0
		})
		class := fmt.Sprintf("CrosShareCopied%d", overlays.Add(1))
		win.Class(class, proc)
		l.hwnd = win.Create(0x80000|0x8|0x80|0x08000000, class, "Kopirano", 0x80000000, 0, 0, 1, 1, 0)
		close(ready)
		win.Loop()
	}()
	<-ready
	return l
}

// toggle opens the list for a person at their mouse, or closes it.
func (l *copiedList) toggle(u user) {
	if l.open.Load() {
		win.Post(l.hwnd, listClose, 0, 0)
		return
	}
	l.arb.mu.Lock()
	at := l.arb.p[u].pos
	if u == local && l.arb.cursorOwner == local {
		at = win.CursorPos()
	}
	l.arb.mu.Unlock()
	l.mu.Lock()
	l.next = listOrder{u: u, at: at}
	l.mu.Unlock()
	win.Post(l.hwnd, listOpen, 0, 0)
}

func (l *copiedList) height() float64 {
	if len(l.all) == 0 {
		return listHead + 58
	}
	return listHead + listRow*float64(min(len(l.all), listRows)) + 12
}

func (l *copiedList) begin() {
	l.mu.Lock()
	o := l.next
	l.mu.Unlock()
	l.u, l.all, l.chosen, l.first, l.drawn, l.small = o.u, l.past.all(), 0, 0, nil, map[uint32]*canvas{}
	k, m := l.k, int32(sheetMargin*l.k)
	w, h := int32(listW*k), int32(l.height()*k)
	area := win.WorkArea(o.at)
	l.x = min(max(o.at.X+int32(14*k), area.Left+int32(8*k)), area.Right-w-int32(8*k)) - m
	l.y = min(max(o.at.Y-int32(20*k), area.Top+int32(8*k)), area.Bottom-h-int32(8*k)) - m
	l.opened = time.Now()
	l.open.Store(true)
	l.arb.setCaptor(&captor{u: o.u,
		key: func(vk uint16) bool {
			if !listWants(vk) {
				win.Post(l.hwnd, listClose, 0, 0) // they have gone on working
				return false
			}
			win.Post(l.hwnd, listKey, uintptr(vk), 0)
			return true
		},
		click: func(at win.Point) {
			r := win.Rect{Left: l.x + m, Top: l.y + m, Right: l.x + m + w, Bottom: l.y + m + h}
			if !within(at, r) {
				win.Post(l.hwnd, listClose, 0, 0)
			}
		}})
	l.show()
	win.Timer(l.hwnd, 10)
}

func listWants(vk uint16) bool {
	switch vk {
	case 0x1B, 0x0D, 0x26, 0x28, 0x2E, 0x21, 0x22:
		return true
	}
	return vk >= '1' && vk <= '9' || vk >= 0x61 && vk <= 0x69
}

func (l *copiedList) key(vk uint16) {
	if !l.open.Load() {
		return
	}
	switch {
	case vk == 0x1B:
		l.close()
	case vk == 0x0D:
		l.take(l.chosen)
	case vk == 0x26:
		l.move(-1)
	case vk == 0x28:
		l.move(1)
	case vk == 0x21:
		l.move(-listRows)
	case vk == 0x22:
		l.move(listRows)
	case vk == 0x2E:
		if l.chosen < len(l.all) {
			l.past.forget(l.all[l.chosen].id)
			l.all = l.past.all()
			l.move(0)
		}
	case vk >= 0x61:
		l.take(l.first + int(vk-0x61))
	default:
		l.take(l.first + int(vk-'1'))
	}
}

func (l *copiedList) move(by int) {
	l.chosen = max(min(l.chosen+by, len(l.all)-1), 0)
	l.first = max(min(l.first, l.chosen), l.chosen-listRows+1)
	l.first = max(min(l.first, len(l.all)-listRows), 0)
	l.drawn = nil
	l.show()
}

func (l *copiedList) take(i int) {
	if i >= 0 && i < len(l.all) {
		u, id := l.u, l.all[i].id
		l.close()
		go l.pick(u, id)
	}
}

func (l *copiedList) close() {
	if l.open.Swap(false) {
		win.StopTimer(l.hwnd)
		win.Show(l.hwnd, 0)
		l.all, l.small, l.drawn = nil, nil, nil
		l.arb.setCaptor(nil)
	}
}

func (l *copiedList) rowAt(p win.Point) int {
	x, y := float64(p.X)/l.k-sheetMargin, float64(p.Y)/l.k-sheetMargin-listHead
	i := int(math.Floor(y / listRow))
	if x < 6 || x > listW-6 || i < 0 || i >= listRows || l.first+i >= len(l.all) {
		return -1
	}
	return l.first + i
}

func (l *copiedList) show() {
	if !l.open.Load() {
		return
	}
	part := min(float64(time.Since(l.opened))/float64(140*time.Millisecond), 1)
	if part == 1 {
		win.StopTimer(l.hwnd)
	}
	if l.drawn == nil {
		l.drawn = l.picture(themeNow())
	}
	rise := (1 - part) * (1 - part)
	win.SetLayered(l.hwnd, int32(l.drawn.w), int32(l.drawn.h), l.drawn.faded(1-rise))
	win.SetPos(l.hwnd, win.Topmost, l.x, l.y+int32(rise*14*l.k), 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
}

func (l *copiedList) picture(th theme) *canvas {
	k, m := l.k, sheetMargin
	c := newSheet(listW, l.height(), 20, k, th)
	c.text(l.texts, (m+20)*k, (m+14)*k, "Kopirano", faceText, 16*k, 200*k, 0, th.ink)
	if len(l.all) == 0 {
		c.text(l.texts, (m+20)*k, (m+listHead-4)*k, "Još ništa nije kopirano", faceBody, 15*k, 340*k, 0, th.soft)
		return c
	}
	c.text(l.texts, (m+listW-20)*k, (m+16)*k, "broj ili klik da pastuješ", faceBody, 13.5*k, 240*k, 1, th.soft)
	_, my, their := l.guest()
	for row := range min(len(l.all)-l.first, listRows) {
		i := l.first + row
		e, y := l.all[i], m+listHead+float64(row)*listRow
		back := th.ground
		if i == l.chosen {
			back = th.hover
			c.round((m+8)*k, y*k, (listW-16)*k, (listRow-2)*k, 12*k, back)
		}
		c.text(l.texts, (m+27)*k, (y+11.5)*k, string(rune('1'+row)), faceText, 14.5*k, 20*k, .5, th.soft)
		dot := their
		if e.mine {
			dot = my
		}
		c.round((m+44)*k, (y+18)*k, 8*k, 8*k, 4*k, dot)
		x := m + 64
		if e.text == "" {
			if p := l.thumb(e); p != nil {
				c.paste(p, int(x*k), int((y+(listRow-2-34)/2)*k))
				x += float64(p.w)/k + 12
			}
			c.text(l.texts, x*k, (y+11)*k, fmt.Sprintf("Slika %d × %d", e.w, e.h), faceBody, 15*k, (m+listW-20-x)*k, 0, th.ink)
			continue
		}
		c.text(l.texts, x*k, (y+11)*k, fit(l.texts, e.line(), faceBody, 15*k, (m+listW-20-x)*k), faceBody, 15*k, (m+listW-18-x)*k, 0, th.ink)
	}
	return c
}

// paste copies an opaque picture into this one.
func (c *canvas) paste(p *canvas, x, y int) {
	for r := range p.h {
		if y+r >= 0 && y+r < c.h {
			copy(c.px[((y+r)*c.w+x)*4:(y+r+1)*c.w*4], p.px[r*p.w*4:(r+1)*p.w*4])
		}
	}
}

func (l *copiedList) thumb(e copied) *canvas {
	if p, ok := l.small[e.id]; ok {
		return p
	}
	var p *canvas
	for _, part := range e.parts {
		if part.kind == partPicture {
			p = thumbnail(part.data, int(60*l.k), int(34*l.k))
		}
	}
	l.small[e.id] = p
	return p
}

// thumbnail makes a small picture of a copied one (a DIB). It knows the usual
// kinds, with 24 or 32 bits, and returns nil for all others.
func thumbnail(b []byte, w, h int) *canvas {
	if len(b) < 40 {
		return nil
	}
	size, pw, ph := int(binary.LittleEndian.Uint32(b)), int(int32(binary.LittleEndian.Uint32(b[4:]))), int(int32(binary.LittleEndian.Uint32(b[8:])))
	bits, packed, used := int(binary.LittleEndian.Uint16(b[14:])), binary.LittleEndian.Uint32(b[16:]), int(binary.LittleEndian.Uint32(b[32:]))
	up := ph > 0 // the last line comes first
	if !up {
		ph = -ph
	}
	if packed == 3 && size == 40 {
		size += 12
	} else if packed != 0 && packed != 3 {
		return nil
	}
	if bits != 24 && bits != 32 || size < 40 || used < 0 || used > 256 || pw < 1 || ph < 1 || pw > 1<<15 || ph > 1<<15 {
		return nil
	}
	line, start := (pw*bits/8+3)&^3, size+4*used
	if start+line*ph > len(b) {
		return nil
	}
	c := newCanvas(w, h)
	k := max(float64(w)/float64(pw), float64(h)/float64(ph)) // fill it, and cut off the rest
	for y := range h {
		for x := range w {
			// The middle of a few points is enough for so small a picture.
			var sum [3]int
			for s := range 4 {
				sx := min(max(int((float64(x)+.25+.5*float64(s%2)-float64(w)/2)/k+float64(pw)/2), 0), pw-1)
				sy := min(max(int((float64(y)+.25+.5*float64(s/2)-float64(h)/2)/k+float64(ph)/2), 0), ph-1)
				if up {
					sy = ph - 1 - sy
				}
				q := b[start+sy*line+sx*bits/8:]
				for j := range sum {
					sum[j] += int(q[j])
				}
			}
			p := c.px[(y*w+x)*4:]
			p[0], p[1], p[2], p[3] = byte(sum[0]/4), byte(sum[1]/4), byte(sum[2]/4), 255
		}
	}
	return c
}

// shorten is for the names of things in messages.
func shorten(s string, most int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= most {
		return string(r)
	}
	return string(r[:most-1]) + "…"
}

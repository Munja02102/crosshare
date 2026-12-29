package win

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Helpers for showing a window of this computer on the other one: which windows
// belong together, what lies under a point, and how to move them.

var (
	pGetWindow          = user32.NewProc("GetWindow")
	pGetLastActivePopup = user32.NewProc("GetLastActivePopup")
	pRealChildFromPoint = user32.NewProc("RealChildWindowFromPoint")
	pScreenToClient     = user32.NewProc("ScreenToClient")
	pClientToScreen     = user32.NewProc("ClientToScreen")
	pGetCursorInfo      = user32.NewProc("GetCursorInfo")
	pSetCursor          = user32.NewProc("SetCursor")
	pSetCapture         = user32.NewProc("SetCapture")
	pReleaseCapture     = user32.NewProc("ReleaseCapture")
	pMapVirtualKey      = user32.NewProc("MapVirtualKeyW")
	pBeginPaint         = user32.NewProc("BeginPaint")
	pEndPaint           = user32.NewProc("EndPaint")
	pInvalidateRect     = user32.NewProc("InvalidateRect")
	pDestroyWindow      = user32.NewProc("DestroyWindow")
	pSetWindowText      = user32.NewProc("SetWindowTextW")
	pIsZoomed           = user32.NewProc("IsZoomed")
	pGetDoubleClickTime = user32.NewProc("GetDoubleClickTime")
	pFillRect           = user32.NewProc("FillRect")
	pCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")
	pBitBlt             = gdi32.NewProc("BitBlt")
)

const (
	WM_SIZE           = 0x0005
	WM_KILLFOCUS      = 0x0008
	WM_PAINT          = 0x000F
	WM_ERASEBKGND     = 0x0014
	WM_SETCURSOR      = 0x0020
	WM_MOUSEACTIVATE  = 0x0021
	WM_GETMINMAXINFO  = 0x0024
	WM_NCCALCSIZE     = 0x0083
	WM_NCHITTEST      = 0x0084
	WM_NCACTIVATE     = 0x0086
	WM_NCLBUTTONDOWN  = 0x00A1
	WM_SYSCHAR        = 0x0106
	WM_SYSCOMMAND     = 0x0112
	WM_CAPTURECHANGED = 0x0215
	WM_EXITSIZEMOVE   = 0x0232

	HTTRANSPARENT = -1
	HTCLIENT      = 1
	HTCAPTION     = 2
	HTMINBUTTON   = 8
	HTMAXBUTTON   = 9
	HTLEFT        = 10
	HTBOTTOMRIGHT = 17

	SWP_NOSIZE     = 0x1
	SWP_NOMOVE     = 0x2
	SWP_NOACTIVATE = 0x10
	SWP_SHOWWINDOW = 0x40
	SWP_ASYNC      = 0x4000

	Topmost    = ^HWND(0)
	NotTopmost = ^HWND(1)
	Bottom     = HWND(1)
)

func owner(h HWND) HWND { r, _, _ := pGetWindow.Call(uintptr(h), 4); return HWND(r) }

func style(h HWND) uint32 {
	r, _, _ := pGetWindowLongPtr.Call(uintptr(h), ^uintptr(15))
	return uint32(r)
}

// Belongs reports whether top is window h itself, or a menu, a list or a dialog
// that window h has opened.
func Belongs(top, h HWND) bool {
	if top == h {
		return h != 0
	}
	if top == 0 || h == 0 {
		return false
	}
	for o, i := owner(top), 0; o != 0 && i < 16; o, i = owner(o), i+1 {
		if o == h {
			return true
		}
	}
	// Menus and tooltips often have no owner, but they live on the same thread
	// and have no title bar.
	const popup, titled = 0x80000000, 0x00C00000
	t, _ := WindowThread(top)
	t2, _ := WindowThread(h)
	s := style(top)
	return t == t2 && owner(top) == 0 && s&popup != 0 && s&titled != titled && !resizable(s)
}

func resizable(style uint32) bool { return style&0x00040000 != 0 }

// LastActive is the window a person should get when they turn to window h: its
// open dialog, or h itself.
func LastActive(h HWND) HWND {
	r, _, _ := pGetLastActivePopup.Call(uintptr(h))
	if p := HWND(r); p != 0 && IsVisible(p) {
		return p
	}
	return h
}

// MovingWindow returns the window somebody is dragging by its title at p. A
// window that is only being resized does not count.
func MovingWindow(p Point) HWND {
	var g guiThreadInfo
	g.size = uint32(unsafe.Sizeof(g))
	pGetGUIThreadInfo.Call(0, uintptr(unsafe.Pointer(&g)))
	if g.flags&2 == 0 || g.movesize == 0 {
		return 0
	}
	const edge = 10
	r := WindowRect(g.movesize)
	if p.X <= r.Left+edge || p.X >= r.Right-edge || p.Y >= r.Bottom-edge {
		return 0
	}
	return g.movesize
}

// HitTest asks a window what lies at p: its content, its title, a button.
func HitTest(h HWND, p Point) int {
	var res uintptr
	r, _, _ := pSendMessageTimeout.Call(uintptr(h), WM_NCHITTEST, 0, pack(p), 2, 100, uintptr(unsafe.Pointer(&res)))
	if r == 0 {
		return HTCLIENT
	}
	return int(int32(res))
}

// OnFrame reports whether a click there would move, resize, shrink or enlarge
// the window. That has to happen to its picture instead.
func OnFrame(part int) bool {
	return part == HTCAPTION || part == HTMINBUTTON || part == HTMAXBUTTON || part >= HTLEFT && part <= HTBOTTOMRIGHT
}

func pack(p Point) uintptr {
	return uintptr(uint32(uint16(p.Y))<<16 | uint32(uint16(p.X)))
}

// Unpack reads a place from a message parameter.
func Unpack(l uintptr) Point { return Point{int32(int16(l)), int32(int16(l >> 16))} }

// PostWheelTo scrolls window h although other windows cover it.
func PostWheelTo(h HWND, p Point, delta int32, horiz, ctrl, shift bool) {
	at := h
	for range 32 {
		q := p
		pScreenToClient.Call(uintptr(at), uintptr(unsafe.Pointer(&q)))
		r, _, _ := pRealChildFromPoint.Call(uintptr(at), uintptr(uint32(q.X))|uintptr(uint32(q.Y))<<32)
		if r == 0 || HWND(r) == at {
			break
		}
		at = HWND(r)
	}
	msg, keys := uint32(WM_MOUSEWHEEL), uint32(0)
	if horiz {
		msg = WM_MOUSEHWHEEL
	}
	if shift {
		keys |= 4
	}
	if ctrl {
		keys |= 8
	}
	Post(at, msg, uintptr(uint32(uint16(delta))<<16|keys), pack(p))
}

// ---- lists of windows ----

var (
	eachMu   sync.Mutex
	eachFunc func(HWND) bool
	eachProc = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(h, _ uintptr) uintptr {
			if eachFunc(HWND(h)) {
				return 1
			}
			return 0
		})
	})
)

// eachWindow goes through all top-level windows from front to back.
func eachWindow(f func(HWND) bool) {
	eachMu.Lock()
	defer eachMu.Unlock()
	eachFunc = f
	pEnumWindows.Call(eachProc(), 0)
}

func cloaked(h HWND) bool {
	var v uint32
	pDwmGetWindowAttribute.Call(uintptr(h), 14, uintptr(unsafe.Pointer(&v)), 4)
	return v != 0
}

func (r Rect) overlaps(o Rect) bool {
	return r.Left < o.Right && o.Left < r.Right && r.Top < o.Bottom && o.Top < r.Bottom
}

func (r Rect) Empty() bool { return r.Right <= r.Left || r.Bottom <= r.Top }

func (r Rect) Clip(o Rect) Rect {
	return Rect{max(r.Left, o.Left), max(r.Top, o.Top), min(r.Right, o.Right), min(r.Bottom, o.Bottom)}
}

// Popup is a menu, a list, a tooltip or a dialog of a window.
type Popup struct {
	Hwnd    HWND
	At      Rect // on the screen
	Covered bool // by a window that has nothing to do with it
}

// Popups lists what window h has opened, from back to front.
func Popups(h HWND) (out []Popup) {
	screen := VirtualScreen()
	var above []Rect
	eachWindow(func(w HWND) bool {
		if w == h || !IsVisible(w) {
			return true
		}
		if !Belongs(w, h) {
			ex, _, _ := pGetWindowLongPtr.Call(uintptr(w), ^uintptr(19))
			if ex&0x20 == 0 && !cloaked(w) && len(above) < 200 { // not one that lets clicks through
				above = append(above, WindowRect(w))
			}
			return true
		}
		r := FrameBounds(w).Clip(screen)
		if r.Empty() || cloaked(w) || className(w) == "SysShadow" {
			return true
		}
		p := Popup{Hwnd: w, At: r}
		for _, a := range above {
			p.Covered = p.Covered || a.overlaps(r)
		}
		out = append([]Popup{p}, out...)
		return true
	})
	return out
}

// Grab copies a part of the screen as BGRA.
func Grab(r Rect) []byte {
	w, h := r.Right-r.Left, r.Bottom-r.Top
	if w <= 0 || h <= 0 {
		return nil
	}
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen)
	dc, _, _ := pCreateCompatibleDC.Call(screen)
	defer pDeleteDC.Call(dc)
	bmp, bits := picture(dc, w, h)
	if bmp == 0 {
		return nil
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)
	if ok, _, _ := pBitBlt.Call(dc, 0, 0, uintptr(w), uintptr(h), screen, uintptr(r.Left), uintptr(r.Top), 0x40CC0020); ok == 0 {
		return nil
	}
	out := append([]byte(nil), unsafe.Slice(Ptr[byte](bits), int(w)*int(h)*4)...)
	for i := 3; i < len(out); i += 4 {
		out[i] = 255
	}
	return out
}

// ---- cursor shapes ----

var cursorIDs = []uint16{32512, 32513, 32514, 32515, 32516, 32642, 32643, 32644, 32645, 32646, 32648, 32649, 32650}

var cursorHandles = sync.OnceValue(func() map[uintptr]uint16 {
	m := map[uintptr]uint16{}
	for _, id := range cursorIDs {
		c, _, _ := pLoadCursor.Call(0, uintptr(id))
		m[c] = id
	}
	return m
})

// CursorShape returns the number of the standard cursor that is shown now, or
// the one of the arrow.
func CursorShape() uint16 {
	i := struct {
		size, flags uint32
		cursor      uintptr
		pt          Point
	}{size: 24}
	pGetCursorInfo.Call(uintptr(unsafe.Pointer(&i)))
	if id := cursorHandles()[i.cursor]; id != 0 {
		return id
	}
	return cursorIDs[0]
}

// SetCursorShape shows a standard cursor over a window of this thread.
func SetCursorShape(id uint16) {
	c, _, _ := pLoadCursor.Call(0, uintptr(id))
	if c != 0 {
		pSetCursor.Call(c)
	}
}

// ---- small things for windows of our own ----

func TakeMouse(h HWND)          { pSetCapture.Call(uintptr(h)) }
func ReleaseCapture()           { pReleaseCapture.Call() }
func Destroy(h HWND)            { pDestroyWindow.Call(uintptr(h)) }
func Repaint(h HWND)            { pInvalidateRect.Call(uintptr(h), 0, 0) }
func Zoomed(h HWND) bool        { r, _, _ := pIsZoomed.Call(uintptr(h)); return r != 0 }
func SetTitle(h HWND, s string) { pSetWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(utf16(s)))) }
func DoubleClick() time.Duration {
	r, _, _ := pGetDoubleClickTime.Call()
	return time.Duration(r) * time.Millisecond
}

// ClientSize is the size of the inside of a window.
func ClientSize(h HWND) (w, hh int32) {
	var r Rect
	pGetClientRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return r.Right, r.Bottom
}

func ToScreen(h HWND, p Point) Point {
	pClientToScreen.Call(uintptr(h), uintptr(unsafe.Pointer(&p)))
	return p
}

func ToClient(h HWND, p Point) Point {
	pScreenToClient.Call(uintptr(h), uintptr(unsafe.Pointer(&p)))
	return p
}

// SideKey turns the general Shift, Ctrl or Alt of a message into the left or
// the right one.
func SideKey(vk, scan uint16, ext bool) uint16 {
	switch vk {
	case 0x10:
		r, _, _ := pMapVirtualKey.Call(uintptr(scan), 3)
		if r == 0xA1 {
			return 0xA1
		}
		return 0xA0
	case 0x11, 0x12:
		k := 0xA2 + (vk-0x11)*2
		if ext {
			k++
		}
		return k
	}
	return vk
}

// Paint answers WM_PAINT with a picture at the top and one colour below it.
func Paint(h HWND, w, hh int32, bgra []byte, below [3]byte) {
	var ps [72]byte
	dc, _, _ := pBeginPaint.Call(uintptr(h), uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(uintptr(h), uintptr(unsafe.Pointer(&ps)))
	if w <= 0 || hh <= 0 || len(bgra) < int(w)*int(hh)*4 {
		return
	}
	cw, ch := ClientSize(h)
	rest := Rect{0, hh, cw, ch}
	brush, _, _ := pCreateSolidBrush.Call(uintptr(below[0]) | uintptr(below[1])<<8 | uintptr(below[2])<<16)
	defer pDeleteObject.Call(brush)
	pFillRect.Call(dc, uintptr(unsafe.Pointer(&rest)), brush)
	mem, _, _ := pCreateCompatibleDC.Call(dc)
	defer pDeleteDC.Call(mem)
	bmp, bits := picture(mem, w, hh)
	if bmp == 0 {
		return
	}
	defer pDeleteObject.Call(bmp)
	copy(unsafe.Slice(Ptr[byte](bits), len(bgra)), bgra)
	old, _, _ := pSelectObject.Call(mem, bmp)
	defer pSelectObject.Call(mem, old)
	pBitBlt.Call(dc, 0, 0, uintptr(w), uintptr(hh), mem, 0, 0, 0x00CC0020)
}

// MinMax is MINMAXINFO, which a window fills in to say how large it may become.
type MinMax struct{ Reserved, MaxSize, MaxPos, MinTrack, MaxTrack Point }

// FitOnScreen moves and resizes window h so that people see it at r, or as near
// as the free part of the monitor allows. Nothing outside the screen can be
// shown or clicked.
func FitOnScreen(h HWND, r Rect) {
	outer, seen := WindowRect(h), FrameBounds(h)
	work := WorkArea(Point{(r.Left + r.Right) / 2, (r.Top + r.Bottom) / 2})
	w, hh := min(r.Right-r.Left, work.Right-work.Left), min(r.Bottom-r.Top, work.Bottom-work.Top)
	x := min(max(r.Left, work.Left), work.Right-w)
	y := min(max(r.Top, work.Top), work.Bottom-hh)
	x, y = x+outer.Left-seen.Left, y+outer.Top-seen.Top
	w += (outer.Right - outer.Left) - (seen.Right - seen.Left)
	hh += (outer.Bottom - outer.Top) - (seen.Bottom - seen.Top)
	SetPos(h, 0, x, y, w, hh, 0x4|SWP_NOACTIVATE) // same place among the others
}

// CanMove reports whether h is an ordinary window of some other program, which
// makes sense on another screen.
func CanMove(h HWND) bool {
	const titled = 0x00C00000
	if !IsVisible(h) || IsIconic(h) || cloaked(h) {
		return false
	}
	switch className(h) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return false
	}
	_, pid := WindowThread(h)
	s := style(h)
	return int(pid) != syscall.Getpid() && (s&titled == titled || resizable(s))
}

// Desktop is the window behind all others.
func Desktop() HWND { r, _, _ := pGetShellWindow.Call(); return HWND(r) }

// NextWindow is the window in front, not counting h and what belongs to it. If
// there is none, it is the desktop.
func NextWindow(h HWND) (next HWND) {
	eachWindow(func(w HWND) bool {
		if w != h && CanMove(w) && !Belongs(w, h) {
			next = w
			return false
		}
		return true
	})
	if next == 0 {
		next = Desktop()
	}
	return next
}

// OnTop reports whether a window always stays in front of ordinary ones.
func OnTop(h HWND) bool {
	ex, _, _ := pGetWindowLongPtr.Call(uintptr(h), ^uintptr(19))
	return ex&0x8 != 0
}

// Raise puts a window in front of the others without making it active. With
// stay it remains there.
func Raise(h HWND, stay bool) {
	SetPos(h, Topmost, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)
	if !stay {
		SetPos(h, NotTopmost, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)
	}
}

// Unzoom gives a maximized window an ordinary size, so that it can get another.
func Unzoom(h HWND) {
	if Zoomed(h) {
		Show(h, 4)
	}
}

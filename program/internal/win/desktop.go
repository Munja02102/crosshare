package win

import (
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	pWindowFromPoint     = user32.NewProc("WindowFromPoint")
	pGetClassName        = user32.NewProc("GetClassNameW")
	pGetAncestor         = user32.NewProc("GetAncestor")
	pGetWindowLongPtr    = user32.NewProc("GetWindowLongPtrW")
	pUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	pGetDC               = user32.NewProc("GetDC")
	pReleaseDC           = user32.NewProc("ReleaseDC")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC            = gdi32.NewProc("DeleteDC")
	pCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteObject        = gdi32.NewProc("DeleteObject")

	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pEmptyClipboard             = user32.NewProc("EmptyClipboard")
	pGetClipboardData           = user32.NewProc("GetClipboardData")
	pSetClipboardData           = user32.NewProc("SetClipboardData")
	pIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	pGetClipboardOwner          = user32.NewProc("GetClipboardOwner")
	pAddClipboardFormatListener = user32.NewProc("AddClipboardFormatListener")
	pRegisterClipboardFormat    = user32.NewProc("RegisterClipboardFormatW")
	pDragQueryFile              = shell32.NewProc("DragQueryFileW")
	pGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	pGlobalLock                 = kernel32.NewProc("GlobalLock")
	pGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	pGlobalSize                 = kernel32.NewProc("GlobalSize")
	pGlobalFree                 = kernel32.NewProc("GlobalFree")
	pCreateMutex                = kernel32.NewProc("CreateMutexW")
)

// RootAt returns the top-level window under a point.
func RootAt(p Point) HWND {
	h, _, _ := pWindowFromPoint.Call(uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32)
	r, _, _ := pGetAncestor.Call(h, 2)
	return HWND(r)
}

// NoActivate reports whether clicking a window leaves the focus where it was.
func NoActivate(h HWND) bool {
	r, _, _ := pGetWindowLongPtr.Call(uintptr(h), ^uintptr(19))
	return r&0x08000000 != 0
}

// FullScreen reports whether the active program covers a whole monitor, as
// games and videos do. A maximized window does not count.
func FullScreen() bool {
	h := Foreground()
	if h == 0 {
		return false
	}
	switch className(h) {
	case "Progman", "WorkerW", "Shell_TrayWnd":
		return false
	}
	if style, _, _ := pGetWindowLongPtr.Call(uintptr(h), ^uintptr(15)); style&0x00C00000 == 0x00C00000 { // has a title bar
		return false
	}
	m := struct {
		size          uint32
		monitor, work Rect
		flags         uint32
	}{size: 40}
	mon, _, _ := pMonitorFromWindow.Call(uintptr(h), 2)
	pGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&m)))
	r := WindowRect(h)
	return r.Left <= m.monitor.Left && r.Top <= m.monitor.Top && r.Right >= m.monitor.Right && r.Bottom >= m.monitor.Bottom
}

var (
	pMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	pCreateFont        = gdi32.NewProc("CreateFontW")
	pGetTextExtent     = gdi32.NewProc("GetTextExtentPoint32W")
	pGetTextExtentEx   = gdi32.NewProc("GetTextExtentExPointW")
	pTextOut           = gdi32.NewProc("TextOutW")
	pSetTextColor      = gdi32.NewProc("SetTextColor")
	pSetBkMode         = gdi32.NewProc("SetBkMode")
)

// typeface turns the name of a face into what Windows knows, and its weight. The
// plain "Segoe UI" is the bold one of the labels; " Regular" asks for the thin one.
func typeface(face string) (string, uintptr) {
	if name, ok := strings.CutSuffix(face, " Regular"); ok {
		return name, 400
	}
	if face == "Segoe UI" {
		return face, 600
	}
	return face, 400 // faces such as Segoe UI Semibold have theirs in the name
}

// TextMask draws one line of text and returns how much of every pixel it covers.
func TextMask(text, face string, height int) (w, h int, cover []byte) {
	u, err := syscall.UTF16FromString(text)
	if err != nil || len(u) < 2 {
		return 0, 0, nil
	}
	n := uintptr(len(u) - 1)
	dc, _, _ := pCreateCompatibleDC.Call(0)
	defer pDeleteDC.Call(dc)
	face, weight := typeface(face)
	font, _, _ := pCreateFont.Call(uintptr(-int32(height)), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(utf16(face)))) // 4: smooth, grey
	defer pDeleteObject.Call(font)
	oldFont, _, _ := pSelectObject.Call(dc, font)
	defer pSelectObject.Call(dc, oldFont)
	var size Point
	pGetTextExtent.Call(dc, uintptr(unsafe.Pointer(&u[0])), n, uintptr(unsafe.Pointer(&size)))
	w, h = int(size.X), int(size.Y)
	if w <= 0 || h <= 0 || w > 2000 {
		return 0, 0, nil
	}
	bmp, bits := picture(dc, size.X, size.Y)
	if bmp == 0 {
		return 0, 0, nil
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)
	pSetTextColor.Call(dc, 0xFFFFFF)
	pSetBkMode.Call(dc, 1)
	pTextOut.Call(dc, 0, 0, uintptr(unsafe.Pointer(&u[0])), n)
	cover = make([]byte, w*h)
	for i, src := 0, unsafe.Slice(Ptr[byte](bits), w*h*4); i < w*h; i++ {
		cover[i] = src[i*4+1]
	}
	return w, h, cover
}

// TextFit says how many letters of a line fit into width pixels.
func TextFit(text, face string, height, width int) int {
	u, err := syscall.UTF16FromString(text)
	if err != nil || len(u) < 2 || width <= 0 {
		return 0
	}
	dc, _, _ := pCreateCompatibleDC.Call(0)
	defer pDeleteDC.Call(dc)
	face, weight := typeface(face)
	font, _, _ := pCreateFont.Call(uintptr(-int32(height)), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(utf16(face))))
	defer pDeleteObject.Call(font)
	old, _, _ := pSelectObject.Call(dc, font)
	defer pSelectObject.Call(dc, old)
	var fits int32
	var size Point
	pGetTextExtentEx.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(width), uintptr(unsafe.Pointer(&fits)), 0, uintptr(unsafe.Pointer(&size)))
	return len([]rune(syscall.UTF16ToString(u[:min(max(int(fits), 0), len(u)-1)])))
}

// WorkArea is the part of a monitor that the taskbar leaves free.
func WorkArea(p Point) Rect {
	m := struct {
		size          uint32
		monitor, work Rect
		flags         uint32
	}{size: 40}
	mon, _, _ := pMonitorFromPoint.Call(uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32, 2)
	pGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&m)))
	return m.work
}

// SystemDPI is the number of pixels per inch of the main monitor.
func SystemDPI() int {
	if r, _, _ := pGetDpiForSystem.Call(); r != 0 {
		return int(r)
	}
	return 96
}

// Front makes a window of this process the active one.
func Front(h HWND) { pSetForegroundWindow.Call(uintptr(h)) }

var (
	pMonitorFromPoint = user32.NewProc("MonitorFromPoint")
	pGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
)

// PostWheel scrolls the window at p without moving the cursor there. It returns
// false for Store apps, which ignore such messages.
func PostWheel(p Point, delta int32, horiz, ctrl, shift bool) bool {
	h, _, _ := pWindowFromPoint.Call(uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32)
	if h == 0 {
		return false
	}
	for _, w := range []HWND{HWND(h), RootAt(p)} {
		switch className(w) {
		case "Windows.UI.Core.CoreWindow", "ApplicationFrameWindow", "ApplicationFrameInputSinkWindow":
			return false
		}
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
	return Post(HWND(h), msg, uintptr(uint32(uint16(delta))<<16|keys), uintptr(uint32(uint16(p.Y))<<16|uint32(uint16(p.X))))
}

func className(h HWND) string {
	b := make([]uint16, 128)
	pGetClassName.Call(uintptr(h), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b)
}

// SingleInstance returns false if another copy already holds the name.
func SingleInstance(name string) bool {
	h, _, err := pCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(utf16(name))))
	if h == 0 && err == syscall.Errno(5) { // the other copy runs as administrator and this one does not
		return false
	}
	if err == syscall.Errno(183) {
		syscall.CloseHandle(syscall.Handle(h)) // or the name would outlive the other copy
		return false
	}
	return true
}

// picture makes an empty 32-bit picture and returns it with its pixels.
func picture(dc uintptr, w, h int32) (bmp, bits uintptr) {
	type header struct {
		size          uint32
		w, h          int32
		planes, bits  uint16
		comp, imgSize uint32
		xp, yp        int32
		used, imp     uint32
		_             uint32
	}
	bi := header{size: 40, w: w, h: -h, planes: 1, bits: 32}
	bmp, _, _ = pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	runtime.KeepAlive(&bi)
	return bmp, bits
}

// SetLayered gives a layered window a premultiplied BGRA picture.
func SetLayered(h HWND, w, hh int32, bgra []byte) {
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen)
	dc, _, _ := pCreateCompatibleDC.Call(screen)
	defer pDeleteDC.Call(dc)
	bmp, bits := picture(dc, w, hh)
	if bmp == 0 {
		return
	}
	defer pDeleteObject.Call(bmp)
	copy(unsafe.Slice(Ptr[byte](bits), len(bgra)), bgra)
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)
	size, src := Point{w, hh}, Point{}
	blend := uint32(255)<<16 | 1<<24 // AC_SRC_OVER, opaque, AC_SRC_ALPHA
	pUpdateLayeredWindow.Call(uintptr(h), screen, 0, uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
}

// ---- clipboard ----

const (
	CF_DIB         = 8
	CF_UNICODETEXT = 13
	CF_HDROP       = 15
)

func ClipFormat(name string) uint32 {
	r, _, _ := pRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(utf16(name))))
	return uint32(r)
}

func ClipListen(h HWND) bool {
	r, _, _ := pAddClipboardFormatListener.Call(uintptr(h))
	return r != 0
}
func ClipOwner() HWND { r, _, _ := pGetClipboardOwner.Call(); return HWND(r) }
func ClipHas(f uint32) bool {
	r, _, _ := pIsClipboardFormatAvailable.Call(uintptr(f))
	return r != 0
}

// ClipOpen retries because another program may hold the clipboard briefly.
func ClipOpen(h HWND) bool {
	for i := 0; i < 40; i++ {
		if r, _, _ := pOpenClipboard.Call(uintptr(h)); r != 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}
func ClipClose() { pCloseClipboard.Call() }
func ClipEmpty() { pEmptyClipboard.Call() }

// ClipGet copies one memory-based format. The clipboard must be open.
func ClipGet(f uint32) []byte {
	h, _, _ := pGetClipboardData.Call(uintptr(f))
	if h == 0 {
		return nil
	}
	n, _, _ := pGlobalSize.Call(h)
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 || n == 0 {
		return nil
	}
	defer pGlobalUnlock.Call(h)
	return append([]byte(nil), unsafe.Slice(Ptr[byte](p), n)...)
}

// ClipSet stores one format. The clipboard must be open and owned by us.
func ClipSet(f uint32, data []byte) bool {
	h := globalCopy(data)
	if h == 0 {
		return false
	}
	if r, _, _ := pSetClipboardData.Call(uintptr(f), h); r == 0 {
		pGlobalFree.Call(h)
		return false
	}
	return true
}

// ClipPromise announces a format whose data is asked for only on paste.
func ClipPromise(f uint32) { pSetClipboardData.Call(uintptr(f), 0) }

// ClipFiles lists the copied files. The clipboard must be open.
func ClipFiles() []string {
	h, _, _ := pGetClipboardData.Call(CF_HDROP)
	if h == 0 {
		return nil
	}
	return dropList(h)
}

// dropList reads the paths out of CF_HDROP data.
func dropList(h uintptr) []string {
	n, _, _ := pDragQueryFile.Call(h, 0xFFFFFFFF, 0, 0)
	var out []string
	for i := uintptr(0); i < n; i++ {
		l, _, _ := pDragQueryFile.Call(h, i, 0, 0)
		b := make([]uint16, l+1)
		pDragQueryFile.Call(h, i, uintptr(unsafe.Pointer(&b[0])), l+1)
		out = append(out, syscall.UTF16ToString(b))
	}
	return out
}

// DropFiles builds the CF_HDROP data for a list of paths.
func DropFiles(paths []string) []byte {
	b := make([]byte, 20)
	b[0] = 20 // offset of the list
	b[16] = 1 // wide characters
	for _, p := range paths {
		u, err := syscall.UTF16FromString(p)
		if err != nil {
			continue
		}
		for _, c := range u {
			b = append(b, byte(c), byte(c>>8))
		}
	}
	return append(b, 0, 0)
}

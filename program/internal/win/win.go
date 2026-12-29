// Package win holds the small set of Win32 bindings CrosShare needs.
// It uses only the standard library, so the program has no dependencies.
package win

import (
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	pSendInput                = user32.NewProc("SendInput")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pAttachThreadInput        = user32.NewProc("AttachThreadInput")
	pGetKeyState              = user32.NewProc("GetKeyState")
	pGetAsyncKeyState         = user32.NewProc("GetAsyncKeyState")
	pGetCursorPos             = user32.NewProc("GetCursorPos")
	pGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	pIsWindow                 = user32.NewProc("IsWindow")
	pIsIconic                 = user32.NewProc("IsIconic")
	pSystemParametersInfo     = user32.NewProc("SystemParametersInfoW")
	pSetFocus                 = user32.NewProc("SetFocus")
	pGetGUIThreadInfo         = user32.NewProc("GetGUIThreadInfo")
	pSetWindowsHookEx         = user32.NewProc("SetWindowsHookExW")
	pUnhookWindowsHookEx      = user32.NewProc("UnhookWindowsHookEx")
	pCallNextHookEx           = user32.NewProc("CallNextHookEx")
	pGetMessage               = user32.NewProc("GetMessageW")
	pTranslateMessage         = user32.NewProc("TranslateMessage")
	pDispatchMessage          = user32.NewProc("DispatchMessageW")
	pPostMessage              = user32.NewProc("PostMessageW")
	pSendMessageTimeout       = user32.NewProc("SendMessageTimeoutW")
	pRegisterClassEx          = user32.NewProc("RegisterClassExW")
	pCreateWindowEx           = user32.NewProc("CreateWindowExW")
	pDefWindowProc            = user32.NewProc("DefWindowProcW")
	pShowWindow               = user32.NewProc("ShowWindow")
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pFindWindow               = user32.NewProc("FindWindowW")
	pFindWindowEx             = user32.NewProc("FindWindowExW")
	pGetWindowText            = user32.NewProc("GetWindowTextW")
	pEnumWindows              = user32.NewProc("EnumWindows")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pLoadCursor               = user32.NewProc("LoadCursorW")
	pSetDpiCtx                = user32.NewProc("SetProcessDpiAwarenessContext")
	pMoveWindow               = user32.NewProc("MoveWindow")
	pGetClientRect            = user32.NewProc("GetClientRect")
	pGetWindowRect            = user32.NewProc("GetWindowRect")

	pGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	pGetModuleHandle    = kernel32.NewProc("GetModuleHandleW")
)

type HWND uintptr

type Point struct{ X, Y int32 }
type Rect struct{ Left, Top, Right, Bottom int32 }

type Msg struct {
	Hwnd    HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      Point
	_       uint32
}

// ---- input injection ----

// Tag marks events injected by CrosShare itself so its hooks ignore them.
const Tag uintptr = 0x43525353

// TestTag marks events that the self test wants treated as physical input.
const TestTag uintptr = 0x43525354

// VKMarker is an unassigned virtual key. It is used to find out when a window
// has consumed its input, and to stop a lone Alt/Win release opening a menu.
const VKMarker = 0xE8

const (
	KeyExtended = 0x1
	KeyUp       = 0x2

	MouseMove       = 0x0001
	MouseLeftDown   = 0x0002
	MouseLeftUp     = 0x0004
	MouseRightDown  = 0x0008
	MouseRightUp    = 0x0010
	MouseMiddleDown = 0x0020
	MouseMiddleUp   = 0x0040
	MouseXDown      = 0x0080
	MouseXUp        = 0x0100
	MouseWheel      = 0x0800
	MouseHWheel     = 0x1000
	MouseVirtual    = 0x4000
	MouseAbsolute   = 0x8000
)

// Input matches INPUT on 64-bit Windows (40 bytes).
type Input struct {
	Type uint32
	_    uint32
	u    [4]uint64
}

type mouseInput struct {
	dx, dy      int32
	data, flags uint32
	time        uint32
	extra       uintptr
}

type keybdInput struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	extra    uintptr
}

func Key(vk, scan uint16, flags uint32, tag uintptr) Input {
	in := Input{Type: 1}
	*(*keybdInput)(unsafe.Pointer(&in.u)) = keybdInput{vk: vk, scan: scan, flags: flags, extra: tag}
	return in
}

// Unicode types a character without depending on the keyboard layout.
func Unicode(c uint16, up bool, tag uintptr) Input {
	f := uint32(0x4)
	if up {
		f |= KeyUp
	}
	return Key(0, c, f, tag)
}

func Mouse(dx, dy int32, data, flags uint32, tag uintptr) Input {
	in := Input{Type: 0}
	*(*mouseInput)(unsafe.Pointer(&in.u)) = mouseInput{dx: dx, dy: dy, data: data, flags: flags, extra: tag}
	return in
}

// MoveTo builds an absolute move to a pixel on the virtual desktop.
func MoveTo(p Point, tag uintptr) Input {
	b := VirtualScreen()
	w, h := int64(b.Right-b.Left), int64(b.Bottom-b.Top)
	x := (int64(p.X-b.Left)*65536 + 32768) / w
	y := (int64(p.Y-b.Top)*65536 + 32768) / h
	return Mouse(int32(x), int32(y), 0, MouseMove|MouseAbsolute|MouseVirtual, tag)
}

func Send(in ...Input) bool {
	if len(in) == 0 {
		return true
	}
	n, _, _ := pSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	return int(n) == len(in)
}

// ---- windows and focus ----

func Foreground() HWND { r, _, _ := pGetForegroundWindow.Call(); return HWND(r) }
func IsWindow(h HWND) bool {
	if h == 0 {
		return false
	}
	r, _, _ := pIsWindow.Call(uintptr(h))
	return r != 0
}
func IsIconic(h HWND) bool  { r, _, _ := pIsIconic.Call(uintptr(h)); return r != 0 }
func IsVisible(h HWND) bool { r, _, _ := pIsWindowVisible.Call(uintptr(h)); return r != 0 }

func WindowThread(h HWND) (tid, pid uint32) {
	r, _, _ := pGetWindowThreadProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
	return uint32(r), pid
}

func CurrentThread() uint32 { r, _, _ := pGetCurrentThreadId.Call(); return uint32(r) }

func Attach(from, to uint32, on bool) bool {
	v := uintptr(0)
	if on {
		v = 1
	}
	r, _, _ := pAttachThreadInput.Call(uintptr(from), uintptr(to), v)
	return r != 0
}

func KeyState(vk int) uint16 { r, _, _ := pGetKeyState.Call(uintptr(vk)); return uint16(r) }

// KeyIsDown reports a key as Windows sees it now, whatever window has the focus.
func KeyIsDown(vk int) bool { r, _, _ := pGetAsyncKeyState.Call(uintptr(vk)); return r&0x8000 != 0 }

// ForegroundLockTimeout reads the delay Windows uses to refuse focus changes.
func ForegroundLockTimeout() uint32 {
	var v uint32
	pSystemParametersInfo.Call(0x2000, 0, uintptr(unsafe.Pointer(&v)), 0)
	return v
}

// SetForegroundLockTimeout changes it for this login session only (not saved).
//
// Windows refuses this to a program that may not come to the front, which is
// every one that starts by itself: with Windows, or after an update. Whoever has
// made the latest input may, so a key that means nothing helps.
func SetForegroundLockTimeout(ms uint32) bool {
	set := func() bool {
		r, _, _ := pSystemParametersInfo.Call(0x2001, 0, uintptr(ms), 0)
		return r != 0
	}
	if set() {
		return true
	}
	for range 5 {
		Send(Key(VKMarker, 0, 0, Tag), Key(VKMarker, 0, KeyUp, Tag))
		time.Sleep(2 * time.Millisecond) // the key has to arrive first
		if set() {
			return true
		}
	}
	return false
}

// Activate gives h the foreground and waits until Windows reports it.
func Activate(h HWND, timeout time.Duration) bool {
	if Foreground() == h {
		return true
	}
	ok := func() bool { return Foreground() == h }
	pSetForegroundWindow.Call(uintptr(h))
	if waitFor(min(timeout, 15*time.Millisecond), ok) {
		waitFocus(h)
		return true
	}
	// Windows refused. Being the source of the latest input, and sharing the
	// input state of the current foreground thread, both lift the refusal.
	me := CurrentThread()
	tid, _ := WindowThread(Foreground())
	Send(Key(VKMarker, 0, 0, Tag), Key(VKMarker, 0, KeyUp, Tag))
	attached := tid != 0 && tid != me && Attach(me, tid, true)
	pSetForegroundWindow.Call(uintptr(h))
	r := waitFor(timeout, ok)
	if attached {
		Attach(me, tid, false)
	}
	if r {
		waitFocus(h)
	}
	return r
}

// waitFocus waits until the window's thread has given a control the keyboard.
// A window becomes the foreground slightly earlier, and keys that arrive in
// between are lost. Some windows never take focus, so the wait is short.
func waitFocus(h HWND) bool {
	tid, _ := WindowThread(h)
	return waitFor(20*time.Millisecond, func() bool {
		// Ask for the foreground thread, not tid: an inactive thread can
		// still report the control that had focus the last time.
		f := FocusedControl()
		if f == 0 {
			return false
		}
		ft, _ := WindowThread(f)
		return ft == tid
	})
}

// Settle waits until a window has handled everything Windows sent it, such as
// the news that it became active.
func Settle(h HWND) {
	var res uintptr
	pSendMessageTimeout.Call(uintptr(h), 0, 0, 0, 2, 30, uintptr(unsafe.Pointer(&res)))
}

// WaitRead waits until the foreground window has read the input sent to it.
//
// A window answers a sent message before it reads its next input, and reads one
// input each time it looks for work. So after a few answers in a row nothing is
// left. Drain is not used for this: attaching to a window makes Windows forget
// that Shift is down, and a capital that is still unread becomes a small letter.
func WaitRead(timeout time.Duration) {
	h := FocusedControl()
	if h == 0 {
		h = Foreground()
	}
	for i, start := 0, time.Now(); i < 8 && time.Since(start) < timeout; i++ {
		Settle(h)
	}
}

// HasRead waits until window h has read the input sent to it so far, as WaitRead
// does for the one in front. It returns false if the window is too busy.
func HasRead(h HWND, limit time.Duration) bool {
	end := time.Now().Add(limit)
	for range 8 {
		left := time.Until(end).Milliseconds()
		if left <= 0 {
			return false
		}
		var res uintptr
		if r, _, _ := pSendMessageTimeout.Call(uintptr(h), 0, 0, 0, 0, uintptr(left), uintptr(unsafe.Pointer(&res))); r == 0 {
			return !IsWindow(h)
		}
	}
	return true
}

// Focus sets focus to a control owned by the calling thread.
func Focus(h HWND) { pSetFocus.Call(uintptr(h)) }

func waitFor(timeout time.Duration, ok func() bool) bool {
	start := time.Now()
	for !ok() {
		el := time.Since(start)
		if el > timeout {
			return false
		}
		if el > time.Millisecond {
			time.Sleep(500 * time.Microsecond)
		}
	}
	return true
}

// Drain waits until the foreground window has taken every input event sent so
// far. It shares the target's key state and sends a marker key: the state only
// flips when the target pulls the marker from its queue, after all the rest.
// The caller must be locked to its OS thread.
func Drain(timeout time.Duration) bool {
	tid, _ := WindowThread(Foreground())
	me := CurrentThread()
	if tid == 0 || tid == me || !Attach(me, tid, true) {
		time.Sleep(4 * time.Millisecond)
		return false
	}
	before := KeyState(VKMarker) & 1
	Send(Key(VKMarker, 0, 0, Tag), Key(VKMarker, 0, KeyUp, Tag))
	ok := waitFor(timeout, func() bool {
		s := KeyState(VKMarker)
		return s&1 != before && s&0x8000 == 0
	})
	Attach(me, tid, false)
	return ok
}

type guiThreadInfo struct {
	size, flags                                   uint32
	active, focus, capture, menu, movesize, caret HWND
	rc                                            Rect
}

// FocusedControl returns the control with keyboard focus in the foreground.
func FocusedControl() HWND {
	var g guiThreadInfo
	g.size = uint32(unsafe.Sizeof(g))
	pGetGUIThreadInfo.Call(0, uintptr(unsafe.Pointer(&g)))
	return g.focus
}

// FocusControl moves focus between controls inside the foreground window.
func FocusControl(h HWND) {
	tid, _ := WindowThread(h)
	me := CurrentThread()
	if tid == 0 || !Attach(me, tid, true) {
		return
	}
	pSetFocus.Call(uintptr(h))
	Attach(me, tid, false)
}

var pMessageBeep = user32.NewProc("MessageBeep")

func Beep() { pMessageBeep.Call(0x40) }

// ---- screen and cursor ----

func CursorPos() Point {
	var p Point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

func metric(i int) int32 { r, _, _ := pGetSystemMetrics.Call(uintptr(i)); return int32(r) }

// VirtualScreen is the desktop on all monitors. Every move of the mouse asks for
// it, so it is kept for a moment.
func VirtualScreen() Rect {
	if s := lastScreen.Load(); s != nil && time.Since(s.at) < 200*time.Millisecond {
		return s.r
	}
	x, y := metric(76), metric(77)
	s := &screen{Rect{x, y, x + metric(78), y + metric(79)}, time.Now()}
	lastScreen.Store(s)
	return s.r
}

type screen struct {
	r  Rect
	at time.Time
}

var lastScreen atomic.Pointer[screen]

// DPIAware makes all coordinates real pixels on every monitor.
func DPIAware() { pSetDpiCtx.Call(^uintptr(3)) }

// ---- messages, hooks, windows ----

const (
	WM_DESTROY         = 0x0002
	WM_ACTIVATE        = 0x0006
	WM_SETTEXT         = 0x000C
	WM_GETTEXT         = 0x000D
	WM_CLOSE           = 0x0010
	WM_KEYDOWN         = 0x0100
	WM_KEYUP           = 0x0101
	WM_CHAR            = 0x0102
	WM_SYSKEYDOWN      = 0x0104
	WM_SYSKEYUP        = 0x0105
	WM_MOUSEMOVE       = 0x0200
	WM_LBUTTONDOWN     = 0x0201
	WM_LBUTTONUP       = 0x0202
	WM_RBUTTONDOWN     = 0x0204
	WM_RBUTTONUP       = 0x0205
	WM_MBUTTONDOWN     = 0x0207
	WM_MBUTTONUP       = 0x0208
	WM_MOUSEWHEEL      = 0x020A
	WM_XBUTTONDOWN     = 0x020B
	WM_XBUTTONUP       = 0x020C
	WM_MOUSEHWHEEL     = 0x020E
	WM_RENDERFORMAT    = 0x0305
	WM_CLIPBOARDUPDATE = 0x031D
	WM_APP             = 0x8000
	WM_TIMER           = 0x0113

	NIN_BALLOONUSERCLICK = 0x0405

	WH_KEYBOARD_LL = 13
	WH_MOUSE_LL    = 14
)

type MouseHook struct {
	Pt                Point
	Data, Flags, Time uint32
	Extra             uintptr
}

type KeyHook struct {
	VK, Scan, Flags, Time uint32
	Extra                 uintptr
}

// Ptr turns a message parameter into a pointer.
func Ptr[T any](l uintptr) *T { return *(**T)(unsafe.Pointer(&l)) }

func SetHook(kind int, cb uintptr) uintptr {
	r, _, _ := pSetWindowsHookEx.Call(uintptr(kind), cb, Module(), 0)
	return r
}
func Unhook(h uintptr) { pUnhookWindowsHookEx.Call(h) }
func NextHook(code, w, l uintptr) uintptr {
	r, _, _ := pCallNextHookEx.Call(0, code, w, l)
	return r
}

// Loop runs a message loop for the current thread until WM_QUIT.
func Loop() {
	var m Msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func Post(h HWND, msg uint32, w, l uintptr) bool {
	r, _, _ := pPostMessage.Call(uintptr(h), uintptr(msg), w, l)
	return r != 0
}

// Timer sends WM_TIMER to a window every ms milliseconds.
func Timer(h HWND, ms int) { pSetTimer.Call(uintptr(h), 1, uintptr(ms), 0) }

func StopTimer(h HWND) { pKillTimer.Call(uintptr(h), 1) }

var (
	pSetTimer  = user32.NewProc("SetTimer")
	pKillTimer = user32.NewProc("KillTimer")
)

func Module() uintptr { r, _, _ := pGetModuleHandle.Call(0); return r }

type wndClassEx struct {
	size, style                        uint32
	proc                               uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	iconSm                             uintptr
}

func utf16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

// Class registers a window class. proc comes from syscall.NewCallback.
func Class(name string, proc uintptr) {
	cur, _, _ := pLoadCursor.Call(0, 32512)
	c := wndClassEx{proc: proc, instance: Module(), name: utf16(name), cursor: cur, background: 6}
	c.size = uint32(unsafe.Sizeof(c))
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&c)))
}

func Create(ex uint32, class, title string, style uint32, x, y, w, h int32, parent HWND) HWND {
	r, _, _ := pCreateWindowEx.Call(uintptr(ex), uintptr(unsafe.Pointer(utf16(class))), uintptr(unsafe.Pointer(utf16(title))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h), uintptr(parent), 0, Module(), 0)
	return HWND(r)
}

func DefProc(h, m, w, l uintptr) uintptr { r, _, _ := pDefWindowProc.Call(h, m, w, l); return r }
func Show(h HWND, cmd int)               { pShowWindow.Call(uintptr(h), uintptr(cmd)) }
func Move(h HWND, x, y, w, hh int32) {
	pMoveWindow.Call(uintptr(h), uintptr(x), uintptr(y), uintptr(w), uintptr(hh), 1)
}
func SetPos(h, after HWND, x, y, w, hh int32, flags uint32) {
	pSetWindowPos.Call(uintptr(h), uintptr(after), uintptr(x), uintptr(y), uintptr(w), uintptr(hh), uintptr(flags))
}
func WindowRect(h HWND) Rect {
	var r Rect
	pGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return r
}

func Child(parent HWND, class string) HWND {
	r, _, _ := pFindWindowEx.Call(uintptr(parent), 0, uintptr(unsafe.Pointer(utf16(class))), 0)
	return HWND(r)
}

func Title(h HWND) string {
	b := make([]uint16, 1024)
	pGetWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b)
}

// ControlText reads the text of a control in any process.
func ControlText(h HWND) string {
	b := make([]uint16, 1<<16)
	var res uintptr
	pSendMessageTimeout.Call(uintptr(h), WM_GETTEXT, uintptr(len(b)), uintptr(unsafe.Pointer(&b[0])), 2, 1000, uintptr(unsafe.Pointer(&res)))
	return syscall.UTF16ToString(b)
}

func SetControlText(h HWND, s string) {
	var res uintptr
	pSendMessageTimeout.Call(uintptr(h), WM_SETTEXT, 0, uintptr(unsafe.Pointer(utf16(s))), 2, 1000, uintptr(unsafe.Pointer(&res)))
}

// Windows lists visible top-level windows.
func Windows() []HWND {
	var out []HWND
	cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
		if IsVisible(HWND(h)) {
			out = append(out, HWND(h))
		}
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return out
}

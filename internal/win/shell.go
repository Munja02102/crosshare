package win

import (
	"syscall"
	"unsafe"
)

var (
	pShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
	pCreateIconIndirect  = user32.NewProc("CreateIconIndirect")
	pCreateBitmap        = gdi32.NewProc("CreateBitmap")
	pCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	pAppendMenu          = user32.NewProc("AppendMenuW")
	pTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pRegisterMessage     = user32.NewProc("RegisterWindowMessageW")
	pChangeMessageFilter = user32.NewProc("ChangeWindowMessageFilterEx")
	pMessageBox          = user32.NewProc("MessageBoxW")
	pAllocConsole        = kernel32.NewProc("AllocConsole")
	pSetConsoleTitle     = kernel32.NewProc("SetConsoleTitleW")
	pGetConsoleWindow    = kernel32.NewProc("GetConsoleWindow")
	pSetConsoleCtrl      = kernel32.NewProc("SetConsoleCtrlHandler")
)

// ErrorBox shows a message that waits for OK.
func ErrorBox(title, text string) {
	pMessageBox.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(title))), 0x10|0x10000)
}

// ---- tray icon ----

// Icon makes an icon from a premultiplied BGRA picture.
func Icon(w, h int32, bgra []byte) uintptr {
	mask, _, _ := pCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, uintptr(unsafe.Pointer(&make([]byte, int((w+15)/16*2*h))[0])))
	color, _, _ := pCreateBitmap.Call(uintptr(w), uintptr(h), 1, 32, uintptr(unsafe.Pointer(&bgra[0])))
	defer pDeleteObject.Call(mask)
	defer pDeleteObject.Call(color)
	info := struct {
		icon, x, y  uint32
		mask, color uintptr
	}{1, 0, 0, mask, color}
	r, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&info)))
	return r
}

type notifyIcon struct {
	size           uint32
	hwnd           HWND
	id, flags, msg uint32
	icon           uintptr
	tip            [128]uint16
	state, mask    uint32
	info           [256]uint16
	version        uint32
	title          [64]uint16
	infoFlags      uint32
	guid           [16]byte
	balloonIcon    uintptr
}

// Tray is one icon next to the clock.
type Tray struct {
	Hwnd HWND
	Msg  uint32 // sent to Hwnd with the mouse message in lParam
}

func (t Tray) call(op uintptr, icon uintptr, tip, balloon string) bool {
	n := notifyIcon{hwnd: t.Hwnd, id: 1, msg: t.Msg, icon: icon, flags: 1 | 2 | 4}
	n.size = uint32(unsafe.Sizeof(n))
	put := func(dst []uint16, s string) {
		u, _ := syscall.UTF16FromString(s)
		copy(dst[:len(dst)-1], u)
	}
	put(n.tip[:], tip)
	if balloon != "" {
		n.flags |= 0x10
		n.infoFlags = 0x10 // no sound
		put(n.title[:], "CrosShare")
		put(n.info[:], balloon)
	}
	r, _, _ := pShellNotifyIcon.Call(op, uintptr(unsafe.Pointer(&n)))
	return r != 0
}

func (t Tray) Add(icon uintptr, tip, balloon string) bool { return t.call(0, icon, tip, balloon) }
func (t Tray) Update(icon uintptr, tip string) bool       { return t.call(1, icon, tip, "") }

// Notify shows a message next to the icon.
func (t Tray) Notify(icon uintptr, tip, balloon string) bool { return t.call(1, icon, tip, balloon) }
func (t Tray) Remove()                                       { t.call(2, 0, "", "") }

// RegisterMessage returns the number of a named message.
func RegisterMessage(name string) uint32 {
	r, _, _ := pRegisterMessage.Call(uintptr(unsafe.Pointer(utf16(name))))
	return uint32(r)
}

// AllowMessage lets programs that are not administrators send msg to h.
func AllowMessage(h HWND, msg uint32) { pChangeMessageFilter.Call(uintptr(h), uintptr(msg), 1, 0) }

// Menu shows a menu at the cursor and returns the chosen item, from 1, or 0.
func Menu(h HWND, items ...string) int {
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	for i, s := range items {
		pAppendMenu.Call(m, 0, uintptr(i+1), uintptr(unsafe.Pointer(utf16(s))))
	}
	p := CursorPos()
	pSetForegroundWindow.Call(uintptr(h)) // or the menu would not close on a click elsewhere
	r, _, _ := pTrackPopupMenu.Call(m, 0x100|0x80|0x2, uintptr(p.X), uintptr(p.Y), 0, uintptr(h), 0)
	Post(h, 0, 0, 0)
	return int(r)
}

// ---- console ----

// OpenConsole gives this process a console window. onCtrlC runs on Ctrl+C.
func OpenConsole(title string, onCtrlC func()) bool {
	if r, _, _ := pAllocConsole.Call(); r == 0 {
		return false
	}
	pSetConsoleTitle.Call(uintptr(unsafe.Pointer(utf16(title))))
	pSetConsoleCtrl.Call(syscall.NewCallback(func(event uintptr) uintptr {
		if event > 1 { // closing the window, logging off
			return 0
		}
		onCtrlC()
		return 1
	}), 1)
	if h, _, _ := pGetConsoleWindow.Call(); h != 0 {
		pSetForegroundWindow.Call(h)
	}
	return true
}

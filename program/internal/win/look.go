package win

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Finding out what somebody has in front of them: the page in a browser, or the
// files chosen in Explorer. Both are asked over COM, and only when the person
// has pressed the shortcut for it.

var (
	pSysAllocString = oleaut32.NewProc("SysAllocString")
	pVariantClear   = oleaut32.NewProc("VariantClear")
	pShellExecute   = shell32.NewProc("ShellExecuteW")
	pQueryImageName = kernel32.NewProc("QueryFullProcessImageNameW")

	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")

	clsidAutomation   = guid{0xFF48DBA4, 0x60EF, 0x4201, [8]byte{0xAA, 0x87, 0x54, 0x10, 0x3E, 0xEF, 0x59, 0x4E}}
	iidAutomation     = guid{0x30CBE57D, 0xD9D0, 0x452A, [8]byte{0xAB, 0x13, 0x7A, 0xC5, 0xAC, 0x48, 0x25, 0xEE}}
	clsidShellWindows = guid{0x9BA05972, 0xF6A8, 0x11CF, [8]byte{0xA4, 0x42, 0, 0xA0, 0xC9, 0x0A, 0x8F, 0x39}}
	iidShellWindows   = guid{0x85CB6900, 0x4D95, 0x11CF, [8]byte{0x96, 0x0C, 0, 0x80, 0xC7, 0xF4, 0xEE, 0x85}}
	iidWebBrowserApp  = guid{0x0002DF05, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidServices       = guid{0x6D5140C1, 0x7436, 0x11CE, [8]byte{0x80, 0x34, 0, 0xAA, 0, 0x60, 0x09, 0xFA}}
	sidTopBrowser     = guid{0x4C96BE40, 0x915C, 0x11CF, [8]byte{0x99, 0xD3, 0, 0xAA, 0, 0x4A, 0xE8, 0x37}}
	iidShellBrowser   = guid{0x000214E2, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type variant struct {
	kind uint16
	_    [3]uint16
	val  uintptr
	_    uintptr
}

func (v *variant) clear() { pVariantClear.Call(ptr(v)) }

func newObject(class, id *guid) (obj uintptr) {
	// 1|4: in this process, or in a server on this computer
	if r, _, _ := pCoCreateInstance.Call(ptr(class), 0, 1|4, ptr(id), ptr(&obj)); r != 0 {
		return 0
	}
	return obj
}

// ask returns another interface of an object, or 0.
func ask(obj uintptr, id *guid) (out uintptr) {
	if obj == 0 || call(obj, 0, ptr(id), ptr(&out)) != 0 {
		return 0
	}
	return out
}

// ProgramOf is the name of the program a window belongs to, such as "chrome".
func ProgramOf(h HWND) string {
	_, pid := WindowThread(h)
	p, err := syscall.OpenProcess(0x1000, false, pid)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(p)
	b := make([]uint16, 1024)
	n := uint32(len(b))
	if r, _, _ := pQueryImageName.Call(uintptr(p), 0, ptr(&b[0]), ptr(&n)); r == 0 {
		return ""
	}
	name := strings.ToLower(filepath.Base(syscall.UTF16ToString(b[:n])))
	return strings.TrimSuffix(name, ".exe")
}

// browsers says how the field with the address can be recognised in each of
// them: property 30012 is the class of a control, and 30011 its name for tests.
var browsers = map[string]struct {
	property uintptr
	value    string
}{
	"chrome": {30012, "OmniboxViewViews"}, "msedge": {30012, "OmniboxViewViews"}, "brave": {30012, "OmniboxViewViews"},
	"opera": {30012, "OmniboxViewViews"}, "vivaldi": {30012, "OmniboxViewViews"}, "firefox": {30011, "urlbar-input"},
}

// IsBrowser reports whether PageAddress can work for a window.
func IsBrowser(h HWND) bool { _, ok := browsers[ProgramOf(h)]; return ok }

// PageAddress reads the address of the page that a browser window shows, as the
// browser writes it, so perhaps without "https://". The calling thread must have
// called StartCOM.
func PageAddress(h HWND) string {
	b, ok := browsers[ProgramOf(h)]
	if !ok {
		return ""
	}
	auto := newObject(&clsidAutomation, &iidAutomation)
	if auto == 0 {
		return ""
	}
	defer release(auto)
	var window, cond, field uintptr
	if call(auto, 6, uintptr(h), ptr(&window)) != 0 || window == 0 {
		return ""
	}
	defer release(window)
	text, _, _ := pSysAllocString.Call(ptr(utf16(b.value)))
	want := &variant{kind: 8, val: text}
	defer want.clear()
	if call(auto, 23, b.property, ptr(want), ptr(&cond)) != 0 || cond == 0 {
		return ""
	}
	defer release(cond)
	if call(window, 5, 4, cond, ptr(&field)) != 0 || field == 0 { // 4: anywhere inside
		return ""
	}
	defer release(field)
	got := &variant{}
	defer got.clear()
	if call(field, 10, 30045, ptr(got)) != 0 || got.kind != 8 || got.val == 0 { // its text
		return ""
	}
	n := *Ptr[uint32](got.val - 4) / 2 // a BSTR has its length in front
	return syscall.UTF16ToString(unsafe.Slice(Ptr[uint16](got.val), n))
}

// IsExplorer reports whether files can be chosen in a window.
func IsExplorer(h HWND) bool {
	switch className(h) {
	case "CabinetWClass", "ExploreWClass", "Progman", "WorkerW":
		return true
	}
	return false
}

// ChosenFiles lists the files and folders chosen in an Explorer window or on
// the desktop. The calling thread must have called OleInit or StartCOM.
func ChosenFiles(h HWND) []string {
	all := newObject(&clsidShellWindows, &iidShellWindows)
	if all == 0 {
		return nil
	}
	defer release(all)
	if c := className(h); c == "Progman" || c == "WorkerW" {
		desktop, none := &variant{kind: 3}, &variant{} // number 0 is the desktop
		var hwnd int32
		var d uintptr
		if call(all, 15, ptr(desktop), ptr(none), 8, ptr(&hwnd), 1, ptr(&d)) != 0 {
			return nil
		}
		defer release(d)
		return chosenIn(d)
	}
	var n int32
	call(all, 7, ptr(&n))
	for i := range min(n, 200) {
		at := &variant{kind: 3, val: uintptr(i)}
		var d uintptr
		if call(all, 8, ptr(at), ptr(&d)) != 0 || d == 0 {
			continue
		}
		var hwnd uintptr
		app := ask(d, &iidWebBrowserApp)
		if app != 0 {
			call(app, 37, ptr(&hwnd))
			release(app)
		}
		if HWND(hwnd) == h {
			defer release(d)
			return chosenIn(d)
		}
		release(d)
	}
	return nil
}

func chosenIn(d uintptr) []string {
	services := ask(d, &iidServices)
	if services == 0 {
		return nil
	}
	defer release(services)
	var browser, view, data uintptr
	if call(services, 3, ptr(&sidTopBrowser), ptr(&iidShellBrowser), ptr(&browser)) != 0 || browser == 0 {
		return nil
	}
	defer release(browser)
	if call(browser, 15, ptr(&view)) != 0 || view == 0 {
		return nil
	}
	defer release(view)
	if call(view, 15, 1, ptr(&iidDataObject), ptr(&data)) != 0 || data == 0 { // 1: what is chosen
		return nil
	}
	defer release(data)
	return draggedFiles(data)
}

// Launch opens a page, a file or a folder with the program that belongs to it.
func Launch(what string) bool {
	r, _, _ := pShellExecute.Call(0, ptr(utf16("open")), ptr(utf16(what)), 0, 0, 5)
	return r > 32
}

// Reveal shows a file in its folder, without opening it.
func Reveal(path string) bool {
	r, _, _ := pShellExecute.Call(0, ptr(utf16("open")), ptr(utf16("explorer.exe")), ptr(utf16(`/select,"`+path+`"`)), 0, 5)
	return r > 32
}

// ---- the user's folder and colours ----

var (
	pKnownFolder   = shell32.NewProc("SHGetKnownFolderPath")
	pTaskMemFree   = ole32.NewProc("CoTaskMemFree")
	idDownloads    = guid{0x374DE290, 0x123F, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
	personalColors = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
)

// Downloads is the folder for what comes from elsewhere, or "".
func Downloads() string {
	var p uintptr
	r, _, _ := pKnownFolder.Call(ptr(&idDownloads), 0, 0, ptr(&p))
	defer pTaskMemFree.Call(p)
	if r != 0 || p == 0 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(Ptr[uint16](p), 1024)[:lengthOf(p)])
}

func lengthOf(p uintptr) (n int) {
	for *Ptr[uint16](p + uintptr(n)*2) != 0 && n < 1023 {
		n++
	}
	return n
}

// DarkMode reports whether the person has chosen dark windows.
func DarkMode() bool {
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16(personalColors), 0, syscall.KEY_READ, &k) != nil {
		return false
	}
	defer syscall.RegCloseKey(k)
	var kind, v, n uint32 = 0, 1, 4
	err := syscall.RegQueryValueEx(k, utf16("AppsUseLightTheme"), nil, &kind, (*byte)(unsafe.Pointer(&v)), &n)
	return err == nil && v == 0
}

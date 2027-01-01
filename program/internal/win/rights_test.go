package win

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
	"testing"
	"unsafe"
)

func TestUserValues(t *testing.T) {
	const key = `Software\CrosShareTest`
	name := fmt.Sprintf("proba %d", os.Getpid())
	defer pRegDeleteKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(key))))
	defer DeleteUserValue(key, name)
	if UserValue(key, name) != nil || UserText(key, name) != "" {
		t.Fatal("it exists already")
	}
	for _, s := range []string{`"C:\Šta & kako\crosshare.exe" -config "x"`, "kratko"} { // again, over the old one
		if err := SetUserText(key, name, s); err != nil {
			t.Fatal(err)
		}
		if got := UserText(key, name); got != s {
			t.Errorf("read %q, not %q", got, s)
		}
	}
	if err := setUserValue(key, name, syscall.REG_BINARY, []byte{3, 0, 0}); err != nil || !bytes.Equal(UserValue(key, name), []byte{3, 0, 0}) {
		t.Error("bytes", err, UserValue(key, name))
	}
	for range 2 { // the second time there is nothing left
		if err := DeleteUserValue(key, name); err != nil {
			t.Error(err)
		}
	}
	if UserValue(key, name) != nil {
		t.Error("it is still there")
	}
	if err := DeleteUserValue(key+`\nema`, name); err != nil {
		t.Error("no such key:", err)
	}
}

var pRegDeleteKey = advapi32.NewProc("RegDeleteKeyW")

func TestStrongerPrograms(t *testing.T) {
	if Elevated() {
		t.Skip("nobody has more rights than an administrator")
	}
	if strongerProcess(uint32(os.Getpid())) {
		t.Error("this program counts as stronger than itself")
	}
	if h, _, _ := pGetShellWindow.Call(); h != 0 && Stronger(HWND(h)) {
		t.Error("Explorer counts as stronger")
	}
	if !strongerProcess(4) { // Windows itself
		t.Error("Windows does not count as stronger")
	}
	if Stronger(0) {
		t.Error("no window counts as stronger")
	}
}

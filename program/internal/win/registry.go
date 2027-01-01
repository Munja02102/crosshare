package win

import (
	"syscall"
	"unsafe"
)

// Values under HKEY_CURRENT_USER, which every program may change for the person
// it runs for, without being an administrator.

var (
	advapi32        = syscall.NewLazyDLL("advapi32.dll")
	pRegCreateKeyEx = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueEx  = advapi32.NewProc("RegSetValueExW")
	pRegDeleteValue = advapi32.NewProc("RegDeleteValueW")
)

// UserValue reads a value. It returns nil if there is none.
func UserValue(key, name string) []byte {
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16(key), 0, syscall.KEY_QUERY_VALUE, &h) != nil {
		return nil
	}
	defer syscall.RegCloseKey(h)
	var n uint32
	if syscall.RegQueryValueEx(h, utf16(name), nil, nil, nil, &n) != nil || n == 0 {
		return nil
	}
	b := make([]byte, n)
	if syscall.RegQueryValueEx(h, utf16(name), nil, nil, &b[0], &n) != nil {
		return nil
	}
	return b[:n]
}

// UserText reads a value that holds text.
func UserText(key, name string) string {
	b := UserValue(key, name)
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return syscall.UTF16ToString(u)
}

// SetUserText stores text, and makes the key if it is not there.
func SetUserText(key, name, text string) error {
	u, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return setUserValue(key, name, syscall.REG_SZ, b)
}

func setUserValue(key, name string, kind uint32, b []byte) error {
	var h syscall.Handle
	r, _, _ := pRegCreateKeyEx.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(key))), 0, 0, 0,
		syscall.KEY_SET_VALUE, 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(h)
	r, _, _ = pRegSetValueEx.Call(uintptr(h), uintptr(unsafe.Pointer(utf16(name))), 0, uintptr(kind), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// DeleteUserValue removes a value. It is no error if there is none.
func DeleteUserValue(key, name string) error {
	var h syscall.Handle
	err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16(key), 0, syscall.KEY_SET_VALUE, &h)
	if err == syscall.ERROR_FILE_NOT_FOUND {
		return nil
	}
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(h)
	if r, _, _ := pRegDeleteValue.Call(uintptr(h), uintptr(unsafe.Pointer(utf16(name)))); r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
		return syscall.Errno(r)
	}
	return nil
}

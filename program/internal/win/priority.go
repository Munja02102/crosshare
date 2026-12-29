package win

import (
	"syscall"
	"unsafe"
)

var (
	pGetCurrentProcess     = kernel32.NewProc("GetCurrentProcess")
	pGetCurrentThread      = kernel32.NewProc("GetCurrentThread")
	pSetPriorityClass      = kernel32.NewProc("SetPriorityClass")
	pSetThreadPriority     = kernel32.NewProc("SetThreadPriority")
	pSetProcessInformation = kernel32.NewProc("SetProcessInformation")
)

// Every mouse move and key press on the computer waits for our hook, so the
// program must get its turn at once even when the processor is busy. It uses
// very little time, so this does not slow other programs down.

const (
	PriorityHigh   = 2  // delivering input, drawing the cursors
	PriorityUrgent = 15 // the hook
)

// PrioritizeProcess puts the program ahead of ordinary ones and stops Windows
// from slowing it down because it has no visible window.
func PrioritizeProcess() {
	h, _, _ := pGetCurrentProcess.Call()
	pSetPriorityClass.Call(h, 0x8000)     // above normal
	for _, what := range []uint32{1, 4} { // processor speed, timer precision (Windows 11 only)
		state := [3]uint32{1, what, 0}
		pSetProcessInformation.Call(h, 4, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
	}
}

var pGetTickCount = kernel32.NewProc("GetTickCount")

// TickCount is the clock Windows stamps input events with, in milliseconds.
func TickCount() uint32 { r, _, _ := pGetTickCount.Call(); return uint32(r) }

// PrioritizeThread raises the calling thread, which must be locked.
func PrioritizeThread(level int) {
	h, _, _ := pGetCurrentThread.Call()
	pSetThreadPriority.Call(h, uintptr(level))
}

var (
	winmm            = syscall.NewLazyDLL("winmm.dll")
	pTimeBeginPeriod = winmm.NewProc("timeBeginPeriod")
	pTimeEndPeriod   = winmm.NewProc("timeEndPeriod")
)

// PreciseTimer makes short waits short. Without it the encoder of the graphics
// card, which looks for finished work in turns, answers up to 15 ms late. It
// costs power, so it is only on while a picture travels.
func PreciseTimer(on bool) {
	if on {
		pTimeBeginPeriod.Call(1)
	} else {
		pTimeEndPeriod.Call(1)
	}
}

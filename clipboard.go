package main

import (
	"log"
	"runtime"
	"sync"
	"syscall"

	"crossshare/internal/win"
)

// clipboard keeps the two computers' clipboards the same: the last thing copied
// on either of them can be pasted on both.
type clipboard struct {
	hwnd    win.HWND
	onParts func([]clipPart)
	onFiles func([]string)
	fetch   func(*download)

	mu      sync.Mutex
	parts   []clipPart // waiting to be put on the clipboard
	pending *download
	current *download // files promised on the clipboard now
}

const maxClip = 64 << 20

func startClipboard(onParts func([]clipPart), onFiles func([]string), fetch func(*download)) *clipboard {
	c := &clipboard{onParts: onParts, onFiles: onFiles, fetch: fetch}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		formats := []uint32{0, win.CF_UNICODETEXT, win.ClipFormat("HTML Format"), win.ClipFormat("Rich Text Format"), win.CF_DIB}
		private := win.ClipFormat("ExcludeClipboardContentFromMonitorProcessing") // set by password managers
		proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			switch m {
			case win.WM_CLIPBOARDUPDATE:
				if o := win.ClipOwner(); (o == 0 || o != c.hwnd) && !win.ClipHas(private) {
					c.changed(formats)
				}
				return 0
			case win.WM_APP:
				c.apply(formats)
				return 0
			case win.WM_RENDERFORMAT:
				c.render(uint32(w))
				return 0
			}
			return win.DefProc(h, m, w, l)
		})
		win.Class("CrossShareClipboard", proc)
		c.hwnd = win.Create(0, "CrossShareClipboard", "CrossShare", 0, 0, 0, 0, 0, 0)
		if !win.ClipListen(c.hwnd) {
			log.Print("clipboard neće raditi: Windows nije dozvolio praćenje")
		}
		close(ready)
		win.Loop()
	}()
	<-ready
	return c
}

// changed runs when somebody copied something on this computer.
func (c *clipboard) changed(formats []uint32) {
	if !win.ClipOpen(c.hwnd) {
		return
	}
	defer win.ClipClose()
	if win.ClipHas(win.CF_HDROP) {
		if files := win.ClipFiles(); len(files) > 0 {
			go c.onFiles(files)
		}
		return
	}
	var parts []clipPart
	total := 0
	for i, f := range formats {
		if f == 0 || !win.ClipHas(f) {
			continue
		}
		b := win.ClipGet(f)
		if total += len(b); total > maxClip {
			log.Print("kopirani sadržaj je prevelik za slanje")
			return
		}
		if len(b) > 0 {
			parts = append(parts, clipPart{byte(i), b})
		}
	}
	if len(parts) > 0 {
		go c.onParts(parts)
	}
}

func (c *clipboard) setParts(p []clipPart) {
	c.mu.Lock()
	c.parts, c.pending = p, nil
	c.mu.Unlock()
	win.Post(c.hwnd, win.WM_APP, 0, 0)
}

func (c *clipboard) setFiles(d *download) {
	c.mu.Lock()
	c.parts, c.pending = nil, d
	c.mu.Unlock()
	win.Post(c.hwnd, win.WM_APP, 0, 0)
}

func (c *clipboard) apply(formats []uint32) {
	c.mu.Lock()
	parts, d := c.parts, c.pending
	c.parts, c.pending = nil, nil
	c.mu.Unlock()
	if parts == nil && d == nil {
		return
	}
	if !win.ClipOpen(c.hwnd) {
		log.Print("clipboard je zauzet, sadržaj nije preuzet")
		return
	}
	defer win.ClipClose()
	win.ClipEmpty()
	c.current = d
	if d != nil {
		win.ClipPromise(win.CF_HDROP)
		return
	}
	for _, p := range parts {
		if p.kind > 0 && int(p.kind) < len(formats) {
			win.ClipSet(formats[p.kind], p.data)
		}
	}
}

// render runs when a program pastes the promised files. It waits for them.
func (c *clipboard) render(f uint32) {
	d := c.current
	if f != win.CF_HDROP || d == nil {
		return
	}
	c.fetch(d)
	<-d.done
	if d.err == nil {
		win.ClipSet(win.CF_HDROP, win.DropFiles(d.paths()))
	}
}

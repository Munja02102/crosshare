package main

import (
	"encoding/binary"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

// What has been copied lately, on both computers. It is kept only in memory and
// is gone when the program ends. Passwords are left out: those that a password
// manager has marked, and those that only look like one.

const (
	historyMost  = 20
	historyBytes = 48 << 20
	previewSize  = 400 // letters
)

type copied struct {
	id    uint32
	parts []clipPart
	text  string // for a picture empty
	w, h  int    // of a picture
	mine  bool   // copied on this computer
	at    time.Time
}

type history struct {
	mu   sync.Mutex
	on   bool
	next uint32
	list []copied // newest first
}

func (h *history) allow(on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on = on; !on {
		h.list = nil
		h.next++
	}
}

// add notes something that has just been copied.
func (h *history) add(parts []clipPart, mine bool) {
	c := copied{parts: parts, mine: mine, at: time.Now()}
	for _, p := range parts {
		switch p.kind {
		case partText:
			c.text = clipText(p.data)
		case partPicture:
			if len(p.data) >= 40 {
				c.w = int(int32(binary.LittleEndian.Uint32(p.data[4:])))
				c.h = max(int(int32(binary.LittleEndian.Uint32(p.data[8:]))), -int(int32(binary.LittleEndian.Uint32(p.data[8:]))))
			}
		case partSecret:
			return
		}
	}
	if strings.TrimSpace(c.text) == "" && c.w <= 0 || looksSecret(c.text) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.on {
		return
	}
	h.next++
	c.id = h.next
	h.list = slices.DeleteFunc(h.list, func(o copied) bool { return same(o, c) })
	h.list = slices.Insert(h.list, 0, c)
	size := 0
	for i, o := range h.list {
		for _, p := range o.parts {
			size += len(p.data)
		}
		if i == historyMost || size > historyBytes {
			h.list = slices.Clone(h.list[:i])
			break
		}
	}
}

// same reports whether two things look alike in the list.
func same(a, b copied) bool {
	if a.text != "" || b.text != "" {
		return a.text == b.text
	}
	return slices.EqualFunc(a.parts, b.parts, func(x, y clipPart) bool { return x.kind == y.kind && string(x.data) == string(y.data) })
}

func (h *history) all() []copied { h.mu.Lock(); defer h.mu.Unlock(); return slices.Clone(h.list) }

// version changes whenever the list does.
func (h *history) version() uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.next<<8 | uint32(len(h.list))
}

func (h *history) get(id uint32) (copied, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.list, func(c copied) bool { return c.id == id })
	if i < 0 {
		return copied{}, false
	}
	return h.list[i], true
}

// forget removes one entry, or with 0 all of them.
func (h *history) forget(id uint32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list = slices.DeleteFunc(h.list, func(c copied) bool { return id == 0 || c.id == id })
}

func clipText(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return syscall.UTF16ToString(u)
}

// line is an entry in one line, for a list.
func (c copied) line() string {
	if c.text == "" {
		return ""
	}
	r := []rune(strings.Join(strings.Fields(c.text), " "))
	return string(r[:min(len(r), previewSize)])
}

// looksSecret guesses whether a text is a password. Not every program marks
// them, and it is better to lose a line from the list than to show a password
// to whoever is looking at the screen.
func looksSecret(s string) bool {
	s = strings.TrimSpace(s)
	n := len([]rune(s))
	if n < 6 || n > 256 || strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "www.") || strings.ContainsAny(s, `\`) {
		return false
	}
	if at := strings.Index(s, "@"); at > 0 && strings.Contains(s[at:], ".") && strings.Count(s, "@") == 1 && !strings.ContainsAny(s, "!#$%^&*") {
		return false // an e-mail address
	}
	if e := filepath.Ext(s); len(e) >= 3 && len(e) <= 6 && !strings.ContainsFunc(e[1:], func(r rune) bool { return !unicode.IsLetter(r) }) {
		return false // the name of a file or of a site
	}
	var lower, upper, digit, sign int
	for _, r := range s {
		switch {
		case unicode.IsLower(r):
			lower = 1
		case unicode.IsUpper(r):
			upper = 1
		case unicode.IsDigit(r):
			digit = 1
		case !strings.ContainsRune(".,;:-_()/", r):
			sign = 1
		}
	}
	return lower+upper+digit+sign >= 3 || n >= 20 && digit == 1 && lower+upper > 0 && sign == 0 && !strings.ContainsAny(s, ".,;:-_()/")
}

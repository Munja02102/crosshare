package main

import "crosshare/internal/win"

// Shortcuts that do one thing: Ctrl+Alt and a letter, all for the left hand,
// because the right one holds the mouse. They belong to the person, not to the
// computer: whoever is over there uses them on the windows over there.

const (
	hotSend   = 'S' // open what is in front of me on the other screen
	hotWindow = 'W' // move my window to the other screen, or bring it back
	hotCopied = 'C' // show what has been copied lately
)

func isHot(vk uint16) bool { return vk == hotSend || vk == hotWindow || vk == hotCopied }

// noteHot handles the shortcuts and reports whether the key is ours. The letter
// stays ours until it goes up, or it would be typed when Ctrl is let go first.
// The caller holds mu.
func (a *arbiter) noteHot(e event) bool {
	if a.eats(local, e) {
		return true
	}
	held := a.p[local].held
	ctrl, alt := has(held, 0xA2) || has(held, 0xA3), has(held, 0xA4) || has(held, 0xA5)
	if !e.down || !isHot(e.vk) || !ctrl || !alt {
		return false
	}
	a.eat(local, e.vk)
	if a.away {
		a.hotFar(e.vk)
	} else {
		go a.hot(local, e.vk)
	}
	return true
}

func (a *arbiter) eat(u user, vk uint16) {
	if a.eaten[u] == nil {
		a.eaten[u] = map[uint16]bool{}
	}
	a.eaten[u][vk] = true
}

// eats reports whether a key has been swallowed on its way down, and so has to
// be on its way up as well.
func (a *arbiter) eats(u user, e event) bool {
	if !a.eaten[u][e.vk] {
		return false
	}
	if !e.down {
		delete(a.eaten[u], e.vk)
	}
	return true
}

// captor is a list on the screen that one person is choosing from. It never
// takes the focus, because that may belong to the other person. Instead it gets
// this person's keys before anybody else does.
type captor struct {
	u     user
	key   func(vk uint16) bool // reports whether it wants the key; must be quick
	click func(at win.Point)   // a button went down, perhaps somewhere else
}

// setCaptor puts a list in charge, or nobody. It tells the one before to close.
func (a *arbiter) setCaptor(c *captor) {
	a.mu.Lock()
	old := a.captor
	a.captor = c
	a.mu.Unlock()
	if old != nil && old != c {
		go old.click(nowhere)
	}
}

var nowhere = win.Point{X: -1 << 20, Y: -1 << 20}

// captured gives a key to the list. The caller holds mu.
func (a *arbiter) captured(u user, e event) bool {
	if a.eats(u, e) {
		return true
	}
	c := a.captor
	if c == nil || c.u != u || !e.down || isModifier(e.vk) || !c.key(e.vk) {
		return false
	}
	a.eat(u, e.vk)
	return true
}

// clicked tells the list where a button went down. The caller holds mu.
func (a *arbiter) clicked(u user, at win.Point) {
	if c := a.captor; c != nil && c.u == u {
		go c.click(at)
	}
}

// windowOf is the window that a person works in.
func (a *arbiter) windowOf(u user) win.HWND {
	a.mu.Lock()
	mine, fg := a.focusOwner == u, a.p[u].fg
	a.mu.Unlock()
	if mine {
		return win.Foreground()
	}
	return fg
}

// turnFrom gives a person the next window, because theirs has gone elsewhere.
func (a *arbiter) turnFrom(u user, h win.HWND) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.do(u, func() {
		a.mu.Lock()
		mine := a.focusOwner == u
		a.mu.Unlock()
		p := &a.p[u]
		if p.fg == h || mine {
			p.fg, p.focus = win.NextWindow(h), 0
		}
		if mine {
			win.Activate(p.fg, 150e6)
		}
	})
}

// typeKeys presses keys together for a person, in order with their other input.
func (a *arbiter) typeKeys(u user, keys ...event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, k := range keys {
		k.kind, k.down = evKey, true
		a.push(u, k)
	}
	for i := len(keys) - 1; i >= 0; i-- {
		k := keys[i]
		k.kind, k.down = evKey, false
		a.push(u, k)
	}
}

// handsFree reports whether a person holds none of Shift, Ctrl, Alt and Win.
func (a *arbiter) handsFree(u user) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for vk := range a.p[u].held {
		if isModifier(vk) {
			return false
		}
	}
	return true
}

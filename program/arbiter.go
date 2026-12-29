package main

import (
	"log"
	"runtime"
	"sync"
	"time"

	"crosshare/internal/win"
)

// The arbiter lets two people share one Windows desktop. Windows has a single
// real cursor and a single focused window, so the arbiter lends them out:
//
//   - The focus belongs to whoever pressed a key or clicked last. When the other
//     person acts, their input waits in a queue while their own window is
//     brought back, then it is delivered there.
//   - The real cursor belongs to whoever needs it. The other person's cursor is
//     drawn as a coloured picture (see overlay.go).
//
// While only the local person is active nothing is queued or delayed: the hook
// lets their input straight through.

type user int

const (
	local  user = 0
	remote user = 1
)

func (u user) other() user { return 1 - u }

type evKind uint8

const (
	evMove evKind = iota + 1
	evButton
	evWheel
	evKey
	evCall
	evGrab // the person's files start to be dragged here
)

type event struct {
	kind     evKind
	down     bool
	ext      bool
	horiz    bool
	button   uint8 // 0 left, 1 right, 2 middle, 3 and 4 side buttons
	vk, scan uint16
	dx, dy   int32
	wheel    int32
	pt       win.Point // where the user's cursor was
	at       time.Time
	call     func()
	win      win.HWND // the window it is meant for, if it came through a picture of it
}

const (
	cursorIdle  = 400 * time.Millisecond  // after this the other person may borrow the cursor
	staleClick  = 1500 * time.Millisecond // clicks that waited longer are dropped
	pushPause   = 500 * time.Millisecond  // a push at the edge starts over after this
	menuKeyHold = 1500 * time.Millisecond // Alt or Win protects the focus this long
	passing     = 40 * time.Millisecond   // the longest a key takes from the hook into Windows
	maxQueue    = 2000
	readTimeout = 60 * time.Millisecond
)

type person struct {
	pos      win.Point
	held     map[uint16]event // keys physically down
	live     map[uint16]event // keys Windows currently sees as down for this person
	buttons  uint8            // mouse buttons Windows sees as down for this person
	fg       win.HWND         // window this person works in
	focus    win.HWND
	missed   win.HWND // had the focus when their field could not be restored
	lastMove time.Time
	pushed   int32 // how far they have pushed past the edge
	pushAt   time.Time
	lastKey  time.Time
	passed   event // the last key the hook let through
	clickPt  win.Point
	clickAt  time.Time // zero once it is known which window the click brought forward
	clickFg  win.HWND  // what was in front just before it
	queue    []event
	pending  int // queued or being delivered
}

// warp records where the real cursor was before we moved it.
type warp struct {
	from win.Point
	at   time.Time
}

type arbiter struct {
	mu          sync.Mutex
	p           [2]person
	focusOwner  user
	cursorOwner user
	present     bool // the remote person is on this desktop
	away        bool // the local person is on the other desktop
	connected   bool
	peerRight   bool
	edgePush    int32     // how far a person must push past the edge to cross
	stayInGames bool      // no crossing while a program covers the whole screen
	carry       *carry    // files the remote person is bringing
	hold        *held     // a window somebody is bringing
	see         [2]look1  // who asks the other one to look at their mouse
	through     bool      // the remote person works in a window of ours that is shown over there
	far         win.Point // where the local person is on the other desktop, as far as we know
	farScreen   win.Point // the size of that desktop
	paused      bool      // the local person wants nobody to cross
	farPaused   bool      // the other person does
	askedAt     time.Time // when we last looked for dragged files at the edge
	nearAt      time.Time // when we last looked for a dragged window near it
	warps       [8]warp   // our latest moves of the real cursor
	warpNext    int

	wake   chan struct{}
	send   func(event)             // forwards local input to the other computer
	enter  func(y float64)         // local person crosses over
	leave  func(y float64)         // remote person goes back
	recall func()                  // local person returns by hotkey
	redraw func()                  // cursors changed
	paste  func()                  // somebody on this desktop pressed Ctrl+V
	catch  func(win.Point)         // looks for files being dragged under the cursor
	bring  func(uint32)            // tells the other computer that the local person carries files
	unhand func()                  // ends the drag of the remote person's files without dropping them
	settle func()                  // waits until the window under the cursor wants those files
	near   func(win.Point)         // the local person drags something near the edge
	pull   func(win.Point)         // the remote person pushes the edge with the button down
	frame  func(win.HWND, int)     // somebody clicked the edge or the title of a window that is shown over there
	point  func(on bool)           // the local person holds "look here", or has let go
	hot    func(u user, vk uint16) // a shortcut was pressed on this computer
	hotFar func(vk uint16)         // the local person pressed one over there
	eaten  [2]map[uint16]bool      // keys that were swallowed and are still down
	captor *captor                 // a list that somebody is choosing from
	swaps  int                     // focus changes, for tests and logs
}

func newArbiter(peerRight bool) *arbiter {
	a := &arbiter{wake: make(chan struct{}, 1), peerRight: peerRight}
	for i := range a.p {
		a.p[i].held = map[uint16]event{}
		a.p[i].live = map[uint16]event{}
	}
	a.p[local].pos = win.CursorPos()
	nop := func(float64) {}
	a.send, a.enter, a.leave = func(event) {}, nop, nop
	a.recall, a.redraw, a.paste = func() {}, func() {}, func() {}
	a.catch, a.bring, a.unhand, a.settle = func(win.Point) {}, func(uint32) {}, func() {}, func() {}
	a.point = func(bool) {}
	a.hot, a.hotFar = func(user, uint16) {}, func(uint16) {}
	a.near, a.pull, a.frame = func(win.Point) {}, func(win.Point) {}, func(win.HWND, int) {}
	return a
}

func isModifier(vk uint16) bool { return vk >= 0xA0 && vk <= 0xA5 || vk == 0x5B || vk == 0x5C }
func opensMenu(vk uint16) bool  { return vk == 0xA4 || vk == 0xA5 || vk == 0x5B || vk == 0x5C }

func clamp(p win.Point, r win.Rect) win.Point {
	return win.Point{X: min(max(p.X, r.Left), r.Right-1), Y: min(max(p.Y, r.Top), r.Bottom-1)}
}

func abs32(v int32) int32 { return max(v, -v) }

func (a *arbiter) signal() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// push queues an event. The caller holds mu.
func (a *arbiter) push(u user, e event) {
	p := &a.p[u]
	e.at = time.Now()
	if n := len(p.queue); e.kind == evMove && n > 0 && p.queue[n-1].kind == evMove {
		p.queue[n-1].pt, p.queue[n-1].win = e.pt, e.win
		return
	}
	if len(p.queue) >= maxQueue && e.kind != evCall && !(e.kind == evKey && !e.down) && !(e.kind == evButton && !e.down) {
		return
	}
	p.queue = append(p.queue, e)
	p.pending++
	a.signal()
}

// do runs f on the delivery thread, in order with the user's other input.
// The caller holds mu.
func (a *arbiter) do(u user, f func()) { a.push(u, event{kind: evCall, call: f}) }

// ---- local, physical input (called from the hook thread; must stay quick) ----

// physicalMove returns true if Windows must not see the event.
func (a *arbiter) physicalMove(pt win.Point) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cur := win.CursorPos()
	dx, dy := pt.X-cur.X, pt.Y-cur.Y
	// If we moved the cursor just now, Windows may have worked out pt from an
	// older place, even from several moves ago. The smallest step is the true one.
	for _, w := range a.warps {
		if time.Since(w.at) < 100*time.Millisecond {
			if x, y := pt.X-w.from.X, pt.Y-w.from.Y; abs32(x)+abs32(y) < abs32(dx)+abs32(dy) {
				dx, dy = x, y
			}
		}
	}
	if a.away {
		if dx != 0 || dy != 0 {
			a.send(event{kind: evMove, dx: dx, dy: dy})
			a.far = clamp(win.Point{X: a.far.X + dx, Y: a.far.Y + dy}, win.Rect{Right: max(a.farScreen.X, 1), Bottom: max(a.farScreen.Y, 1)})
		}
		return true
	}
	p := &a.p[local]
	p.lastMove = time.Now()
	direct := a.cursorOwner == local && p.pending == 0
	raw := pt
	if !direct {
		raw = win.Point{X: p.pos.X + dx, Y: p.pos.Y + dy}
	}
	b := win.VirtualScreen()
	from := p.pos.X
	if direct {
		from = cur.X
	}
	if direct && a.open() && p.buttons == 1 {
		// Perhaps files are being dragged. Finding out must not hold up the mouse.
		if a.pushing(p, from, raw.X, b) && time.Since(a.askedAt) > pushPause {
			a.askedAt, p.pushed = time.Now(), 0
			go a.catch(clamp(raw, b))
		} else if d := edgeDistance(raw.X, b, a.peerRight); d < nearEdge && d > 0 && time.Since(a.nearAt) > time.Second {
			a.nearAt = time.Now()
			go a.near(clamp(raw, b))
		}
		p.pos = clamp(raw, b)
		return false
	}
	crossed := a.pushes(p, from, raw.X, b)
	p.pos = clamp(raw, b)
	if a.hold != nil && a.hold.u == local {
		a.hold.to(p.pos)
		crossed = false
	}
	if crossed && a.stayInGames && win.FullScreen() {
		p.pushed, crossed = 0, false
	}
	if a.open() && p.buttons == 0 && crossed {
		a.goAway(b, func() {}, func() {})
		return true
	}
	if direct {
		return false
	}
	a.push(local, event{kind: evMove, pt: p.pos})
	a.redraw()
	return true
}

// pushes reports whether a move from x to raw makes the person cross to the
// other computer. Only movement made while already at the edge counts, so that
// aiming for a button in the corner does not carry them over. The caller holds mu.
func (a *arbiter) pushes(p *person, x, raw int32, b win.Rect) bool {
	if p.buttons != 0 {
		p.pushed = 0
		return false
	}
	return a.pushing(p, x, raw, b)
}

// pushing is the same without regard to the buttons.
func (a *arbiter) pushing(p *person, x, raw int32, b win.Rect) bool {
	beyond, atEdge := raw-(b.Right-1), x >= b.Right-1
	if !a.peerRight {
		beyond, atEdge = b.Left-raw, x <= b.Left
	}
	if beyond < 0 || time.Since(p.pushAt) > pushPause {
		p.pushed = 0
	}
	if beyond <= 0 {
		return false
	}
	p.pushAt = time.Now()
	if atEdge {
		p.pushed += beyond
	}
	return p.pushed >= a.edgePush
}

// nearEdge is how close to the edge somebody who drags a window has to come for
// the helpers to be started. They need a moment, and may not be needed at all.
const nearEdge = 300

func edgeDistance(x int32, b win.Rect, right bool) int32 {
	if right {
		return b.Right - 1 - x
	}
	return x - b.Left
}

func heightFraction(y int32, b win.Rect) float64 { return float64(y-b.Top) / float64(b.Bottom-b.Top) }

// goAway hands the local person to the other computer. The two functions run
// before and after their keys and buttons are let go. The caller holds mu.
func (a *arbiter) goAway(b win.Rect, before, after func()) {
	a.away = true
	a.clicked(local, nowhere)
	a.p[local].pushed = 0
	y := heightFraction(a.p[local].pos.Y, b)
	a.far = win.Point{Y: int32(y * float64(a.farScreen.Y))}
	if !a.peerRight {
		a.far.X = max(a.farScreen.X-1, 0)
	}
	a.enter(y)
	a.do(local, func() {
		before()
		a.release(local)
		after()
		a.mu.Lock()
		park := a.cursorOwner == local
		pt := win.Point{X: b.Right - 1, Y: a.p[local].pos.Y}
		a.mu.Unlock()
		if park {
			a.moveReal(pt)
		}
	})
	a.redraw()
}

// comeBack returns the local person to this desktop at the given height.
func (a *arbiter) comeBack(y float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.away {
		return
	}
	a.away = false
	b := win.VirtualScreen()
	x := b.Left + 2
	if a.peerRight {
		x = b.Right - 3
	}
	a.p[local].pos = clamp(win.Point{X: x, Y: b.Top + int32(y*float64(b.Bottom-b.Top))}, b)
	a.p[local].lastMove = time.Now()
	clear(a.p[local].held)
	a.push(local, event{kind: evMove, pt: a.p[local].pos})
	a.redraw()
}

func (a *arbiter) physicalButton(btn uint8, down bool, pt win.Point) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.away {
		a.send(event{kind: evButton, button: btn, down: down})
		return true
	}
	if btn == 0 && !down && a.letGo(local) {
		return true
	}
	p := &a.p[local]
	if down {
		a.clicked(local, p.pos)
	}
	bit := uint8(1) << btn
	if a.cursorOwner == local && a.focusOwner == local && p.pending == 0 {
		if down {
			p.buttons |= bit
			p.clickPt, p.clickAt, p.clickFg = pt, time.Now(), win.Foreground()
		} else {
			p.buttons &^= bit
			a.signal() // the other person may have been waiting for this
		}
		return false
	}
	a.push(local, event{kind: evButton, button: btn, down: down, pt: p.pos})
	return true
}

func (a *arbiter) physicalWheel(delta int32, horiz bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := event{kind: evWheel, wheel: delta, horiz: horiz, pt: a.p[local].pos}
	if a.away {
		a.send(e)
		return true
	}
	if a.cursorOwner == local && a.p[local].pending == 0 {
		return false
	}
	a.push(local, e)
	return true
}

func (a *arbiter) physicalKey(e event) bool {
	e.kind = evKey
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.p[local]
	if e.down {
		p.held[e.vk] = e
	} else {
		delete(p.held, e.vk)
	}
	// Ctrl+Alt+Home: everybody back to their own computer.
	if e.vk == 0x24 && e.down && (has(p.held, 0xA2) || has(p.held, 0xA3)) && (has(p.held, 0xA4) || has(p.held, 0xA5)) {
		if a.away {
			a.recall()
		} else if a.present {
			a.leaveRemote(0.5)
		}
		return true
	}
	if a.noteSee(e) || a.noteHot(e) || !a.away && a.captured(local, e) {
		return true
	}
	if a.away {
		a.send(e)
		return true
	}
	a.notePaste(p, e)
	if a.focusOwner == local && p.pending == 0 {
		p.lastKey = time.Now()
		p.passed = e
		p.passed.at = p.lastKey
		if e.down {
			p.live[e.vk] = e
		} else {
			delete(p.live, e.vk)
			a.signal()
		}
		return false
	}
	a.push(local, e)
	return true
}

// look1 is one person holding "look here".
type look1 struct {
	on, key bool // key: the letter is down, whatever happened to Ctrl and Alt
	at      time.Time
}

// seeLimit ends the circles if Windows never told us that the key went up, as
// happens when the screen is locked. Held keys repeat, which keeps them going.
const (
	seeLimit  = 12 * time.Second
	seeRepeat = 4 * time.Second
)

// noteSee handles Ctrl+Alt+A, which can be held with the left hand while the
// right one points. It reports whether the key is ours. The caller holds mu.
func (a *arbiter) noteSee(e event) bool {
	s, held := &a.see[local], a.p[local].held
	ctrl, alt := has(held, 0xA2) || has(held, 0xA3), has(held, 0xA4) || has(held, 0xA5)
	was := s.on
	if e.vk == 'A' {
		if !e.down {
			ours := s.key
			s.on, s.key = false, false
			a.tellSee(was)
			return ours
		}
		if !s.key && !(ctrl && alt) {
			return false
		}
		s.key = true
		if s.on = ctrl && alt; s.on && (!was || time.Since(s.at) > seeRepeat) {
			s.at = time.Now()
			was = false // tell the other side again
		}
		a.tellSee(was)
		return true
	}
	s.on = s.on && ctrl && alt
	a.tellSee(was)
	return false
}

func (a *arbiter) tellSee(was bool) {
	if on := a.see[local].on; on != was {
		a.point(on)
		a.redraw()
	}
}

// remoteSee notes that the other person holds "look here".
func (a *arbiter) remoteSee(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.see[remote] = look1{on: on, at: time.Now()}
	a.redraw()
}

// notePaste reports Ctrl+V. The caller holds mu.
func (a *arbiter) notePaste(p *person, e event) {
	if e.down && e.vk == 'V' && (has(p.held, 0xA2) || has(p.held, 0xA3)) {
		a.paste()
	}
}

func has(m map[uint16]event, k uint16) bool { _, ok := m[k]; return ok }

// ---- remote input (called from the network) ----

func (a *arbiter) remoteEnter(y float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.paused { // an older program, or one that has not heard of it yet
		a.leave(y)
		return
	}
	b := win.VirtualScreen()
	x := b.Left
	if a.peerRight {
		x = b.Right - 1
	}
	a.p[remote].pos = clamp(win.Point{X: x, Y: b.Top + int32(y*float64(b.Bottom-b.Top))}, b)
	clear(a.p[remote].held)
	a.present = true
	a.carry = nil
	a.p[remote].pushed = 0
	a.redraw()
}

// leaveRemote sends the remote person home. The caller holds mu.
func (a *arbiter) leaveRemote(y float64) {
	if !a.present {
		return
	}
	a.dropRemote()
	a.leave(y)
}

// dropRemote forgets the remote person and lets go of everything they held.
// The caller holds mu.
func (a *arbiter) dropRemote() {
	a.present = false
	a.clicked(remote, nowhere)
	a.letGo(remote)
	if a.carry != nil && !a.carry.started {
		a.carry = nil
	}
	a.p[remote].held = map[uint16]event{}
	// Deliver what is already queued, then hand the cursor back.
	a.do(remote, func() {
		a.release(remote)
		a.mu.Lock()
		back := a.cursorOwner == remote && !a.away
		pt := a.p[local].pos
		a.cursorOwner = local
		a.mu.Unlock()
		if back {
			a.moveReal(pt)
		}
		a.redraw()
	})
	a.redraw()
}

func (a *arbiter) remoteInput(e event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.present {
		return
	}
	p := &a.p[remote]
	switch e.kind {
	case evMove:
		b, from := win.VirtualScreen(), p.pos.X
		raw := win.Point{X: p.pos.X + e.dx, Y: p.pos.Y + e.dy}
		// Whoever carries files back over the edge has changed their mind.
		carrying := a.carry != nil && a.carry.started
		var crossed bool
		if carrying {
			crossed = a.pushing(p, p.pos.X, raw.X, b)
		} else {
			crossed = a.pushes(p, p.pos.X, raw.X, b)
		}
		p.pos = clamp(raw, b)
		p.lastMove = time.Now()
		if (p.buttons == 0 && len(p.queue) == 0 || carrying) && crossed {
			if a.hold != nil && a.hold.u == remote {
				a.hold.returned = true
				a.letGo(remote)
			}
			a.leaveRemote(heightFraction(p.pos.Y, b))
			return
		}
		if a.hold != nil && a.hold.u == remote {
			a.hold.to(p.pos)
			a.redraw()
			return // nothing below the window they carry should notice
		}
		if p.buttons == 1 && !carrying && a.pushing(p, from, raw.X, b) && time.Since(a.askedAt) > pushPause {
			a.askedAt, p.pushed = time.Now(), 0
			go a.pull(p.pos)
		}
		a.redraw()
	case evButton:
		if e.down {
			a.clicked(remote, p.pos)
		}
		if e.button == 0 && !e.down && a.letGo(remote) {
			return
		}
		if c := a.carry; c != nil && !c.ready && !c.released && e.button == 0 && !e.down {
			// Let go before the files got here. They will be dropped at this place.
			c.released, c.at = true, p.pos
			return
		}
	case evKey:
		if a.carry != nil && e.vk == 0x1B {
			if e.down {
				a.do(remote, a.endCarry)
			}
			return
		}
		if e.down {
			p.held[e.vk] = e
		} else {
			delete(p.held, e.vk)
		}
		if a.captured(remote, e) {
			return
		}
		a.notePaste(p, e)
	}
	e.pt = p.pos
	a.push(remote, e)
}

// open reports whether people may cross between the computers. The caller
// holds mu.
func (a *arbiter) open() bool { return a.connected && !a.paused && !a.farPaused }

// setPaused keeps both people on their own computers, and sends them home first.
func (a *arbiter) setPaused(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.paused = on
	if !on {
		return
	}
	if a.away {
		a.recall()
	}
	if a.present {
		a.leaveRemote(heightFraction(a.p[remote].pos.Y, win.VirtualScreen()))
	}
}

func (a *arbiter) setConnected(on bool) {
	if !on {
		a.comeBack(0.5)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.connected, a.farPaused = on, false
	if !on {
		a.letGo(local)
		a.see[remote].on = false
	}
	if !on && a.present {
		a.dropRemote()
	}
}

// ---- files carried over the edge ----

// carry is a drag of files that has come over from the other computer.
type carry struct {
	serial   uint32
	label    string // shown next to the cursor
	ready    bool   // the files can be dragged; the drag is queued
	started  bool   // Windows is dragging them, with the button down
	released bool   // the person let go before the files were ready
	at       win.Point
	drag     func(at win.Point, press func()) bool
	done     chan struct{} // closed when Windows has finished with them
}

// carryAway takes the files the local person is dragging to the other computer.
// It returns false if the person has done something else in the meantime.
func (a *arbiter) carryAway(serial uint32, before, after func()) bool {
	return a.carryOver(before, after, func() { a.bring(serial) })
}

// carryOver takes the local person across with the button down. announce tells
// the other computer what they bring, right after it has heard of the person.
func (a *arbiter) carryOver(before, after, announce func()) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.p[local]
	if a.away || !a.open() || a.cursorOwner != local || p.buttons != 1 || p.pending != 0 {
		return false
	}
	a.goAway(win.VirtualScreen(), before, after)
	announce()
	return true
}

// carryHome sends the remote person home with the button down.
func (a *arbiter) carryHome(announce func()) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.p[remote]
	if !a.present || p.buttons != 1 {
		return false
	}
	a.leaveRemote(heightFraction(p.pos.Y, win.VirtualScreen()))
	announce()
	return true
}

// ---- windows carried over the edge ----

// held is a window that follows somebody's cursor until they let go of the
// button. Windows does not know about that button: it was pressed on the other
// computer.
type held struct {
	u     user
	place chan win.Point // the latest place
	end   func()
	back  func() // instead of end, if they carried it back over the edge

	returned bool
}

func (h *held) to(p win.Point) {
	for {
		select {
		case h.place <- p:
			return
		default:
		}
		select {
		case <-h.place:
		default:
		}
	}
}

// holdWindow lets a window follow the cursor of u. move and end run on a thread
// of their own, because moving a window can take long.
func (a *arbiter) holdWindow(u user, move func(win.Point), end, back func()) {
	h := &held{u: u, place: make(chan win.Point, 1), end: end, back: back}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hold != nil {
		a.letGo(a.hold.u)
	}
	if u == remote && !a.present || u == local && a.away {
		go end()
		return
	}
	a.hold = h
	h.to(a.p[u].pos)
	go func() {
		for p := range h.place {
			move(p)
		}
		if h.returned {
			h.back()
		} else {
			h.end()
		}
	}()
}

// letGo ends a hold and reports whether there was one. The caller holds mu.
func (a *arbiter) letGo(u user) bool {
	h := a.hold
	if h == nil || h.u != u {
		return false
	}
	a.hold = nil
	close(h.place)
	return true
}

// ---- input through the picture of a window ----

// windowInput takes what somebody on the other computer did in the picture of
// window h. It is delivered like the input of a guest, at e.pt.
func (a *arbiter) windowInput(h win.HWND, e event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.present {
		return // the guest is here in person, and there is only one of them
	}
	a.through = true
	p := &a.p[remote]
	e.win = h
	switch e.kind {
	case evMove, evButton, evWheel:
		p.pos = e.pt
	case evKey:
		if e.down {
			p.held[e.vk] = e
		} else {
			delete(p.held, e.vk)
		}
		a.notePaste(p, e)
	default:
		return
	}
	a.push(remote, e)
}

// windowDone lets go of whatever is held through a picture.
func (a *arbiter) windowDone() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.through {
		return
	}
	a.through = false
	if !a.present {
		a.p[remote].held = map[uint16]event{}
		a.do(remote, func() { a.release(remote); a.redraw() })
	}
}

// reach prepares window e.win for an event and reports whether the event may be
// delivered in the usual way.
func (a *arbiter) reach(u user, e event) bool {
	p := &a.p[u]
	if !win.IsWindow(e.win) {
		return false
	}
	here := func() bool { return win.Belongs(win.RootAt(e.pt), e.win) }
	switch e.kind {
	case evMove:
		return p.buttons != 0 || here() // never over somebody else's window
	case evWheel:
		if here() {
			return true
		}
		a.mu.Lock()
		ctrl, shift := has(p.held, 0xA2) || has(p.held, 0xA3), has(p.held, 0xA0) || has(p.held, 0xA1)
		a.mu.Unlock()
		win.PostWheelTo(e.win, e.pt, e.wheel, e.horiz, ctrl, shift) // stays behind the other windows
		return false
	case evKey:
		return !e.down || a.face(u, e.win)
	case evButton:
		if !e.down {
			return true
		}
		if time.Since(e.at) > staleClick {
			return false
		}
		if !here() {
			if !a.face(u, e.win) {
				return false
			}
			win.Raise(p.fg, win.OnTop(p.fg)) // it may be active and still lie behind the others
			for end := time.Now().Add(100 * time.Millisecond); !here(); time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					log.Printf("klik u prozor %q nije uspeo, jer ga na njegovom računaru nešto prekriva", win.Title(e.win))
					return false
				}
			}
		}
		if e.button == 0 && win.RootAt(e.pt) == e.win {
			if part := win.HitTest(e.win, e.pt); win.OnFrame(part) {
				a.face(u, e.win)
				a.frame(e.win, part)
				return false
			}
		}
	}
	return true
}

// face brings window h, or a dialog that belongs to it, to the front and gives
// it to u.
func (a *arbiter) face(u user, h win.HWND) bool {
	p := &a.p[u]
	a.mu.Lock()
	mine := a.focusOwner == u
	a.mu.Unlock()
	if mine && win.Belongs(win.Foreground(), h) {
		return true
	}
	if !win.Belongs(p.fg, h) || !win.IsWindow(p.fg) {
		p.fg, p.focus = win.LastActive(h), 0
	}
	if !mine {
		return a.takeFocus(u, true)
	}
	return win.Activate(p.fg, 150*time.Millisecond)
}

// remoteCarries notes that the remote person holds files that are on their way.
func (a *arbiter) remoteCarries(serial uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.present {
		a.carry = &carry{serial: serial, label: "fajlovi…", done: make(chan struct{})}
		a.redraw()
	}
}

func (a *arbiter) carries(serial uint32) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.carry != nil && a.carry.serial == serial
}

func (a *arbiter) labelCarry(serial uint32, label string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.carry; c != nil && c.serial == serial {
		c.label = label
		a.redraw()
	}
}

// carryReady lets the person drag the files. drag must press the button with
// the function it gets and return once Windows is dragging. carryReady returns
// false if the person does not want the files any more.
func (a *arbiter) carryReady(serial uint32, drag func(at win.Point, press func()) bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.carry
	if c == nil || c.serial != serial || c.ready {
		return false
	}
	c.ready, c.drag = true, drag
	pt := a.p[remote].pos
	if c.released {
		pt = c.at
	}
	a.push(remote, event{kind: evGrab, pt: pt})
	if c.released {
		a.push(remote, event{kind: evButton, pt: pt})
	}
	return true
}

// carryLost forgets files that will never come.
func (a *arbiter) carryLost(serial uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.carry != nil && a.carry.serial == serial && !a.carry.ready {
		a.carry = nil
		a.redraw()
	}
}

// carryDone runs when Windows has finished the drag, whatever came of it.
func (a *arbiter) carryDone() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.carry; c != nil && c.started {
		close(c.done)
		a.carry = nil
		a.redraw()
	}
}

// ---- delivery ----

// blocked reports whether u must wait because the other person is in the middle
// of something that a focus change would break. The caller holds mu.
func (a *arbiter) blocked(u user, k evKind) bool {
	o := &a.p[u.other()]
	if k == evCall || k == evMove {
		return false
	}
	if k == evGrab {
		k = evButton
	}
	if o.buttons != 0 {
		return u == local || k != evWheel // the remote person can scroll without the cursor
	}
	if k != evWheel && a.focusOwner == u.other() && time.Since(o.lastKey) < menuKeyHold {
		for vk := range o.live {
			if opensMenu(vk) {
				return true
			}
		}
	}
	return false
}

// next picks the event to deliver, oldest first, but stays with the current
// focus owner for a moment so that letters travel in groups.
// The caller holds mu.
func (a *arbiter) next() (user, event, bool) {
	best, found := local, false
	for _, u := range []user{a.focusOwner, a.focusOwner.other()} {
		q := a.p[u].queue
		if len(q) == 0 || a.blocked(u, q[0].kind) {
			continue
		}
		if !found {
			best, found = u, true
		} else if a.p[best].queue[0].at.Sub(q[0].at) > 30*time.Millisecond {
			best = u
		}
	}
	if !found {
		return 0, event{}, false
	}
	p := &a.p[best]
	e := p.queue[0]
	p.queue = p.queue[1:]
	return best, e, true
}

// run delivers queued input. It must be the only caller of the methods below.
func (a *arbiter) run() {
	runtime.LockOSThread()
	win.PrioritizeThread(win.PriorityHigh)
	for {
		a.mu.Lock()
		u, e, ok := a.next()
		blocked := len(a.p[local].queue)+len(a.p[remote].queue) > 0
		a.mu.Unlock()
		if !ok {
			if !blocked { // most of the time: nothing runs until somebody does something
				<-a.wake
				continue
			}
			select {
			case <-a.wake:
			case <-time.After(50 * time.Millisecond): // perhaps they may go on now
			}
			continue
		}
		a.deliver(u, e)
		a.mu.Lock()
		a.p[u].pending--
		a.mu.Unlock()
	}
}

func (a *arbiter) deliver(u user, e event) {
	p := &a.p[u]
	if e.win != 0 && !a.reach(u, e) {
		return
	}
	switch e.kind {
	case evCall:
		e.call()
	case evMove:
		if a.takeCursor(u, false) {
			a.moveReal(e.pt)
		}
	case evWheel:
		if time.Since(e.at) > staleClick || u == remote && a.scrollInPlace(e) || !a.takeCursor(u, true) {
			return
		}
		f := uint32(win.MouseWheel)
		if e.horiz {
			f = win.MouseHWheel
		}
		a.moveReal(e.pt)
		win.Send(win.Mouse(0, 0, uint32(e.wheel), f, win.Tag))
	case evButton:
		a.deliverButton(u, e)
	case evGrab:
		a.deliverGrab(e)
	case evKey:
		if !e.down {
			a.mu.Lock()
			live := has(p.live, e.vk)
			delete(p.live, e.vk)
			a.mu.Unlock()
			if live {
				a.keyUp(e)
			}
			return
		}
		if !a.takeFocus(u, true) {
			return
		}
		a.mu.Lock()
		p.live[e.vk] = e
		p.lastKey = time.Now()
		a.mu.Unlock()
		win.Send(keyInput(e, false))
	}
}

func (a *arbiter) deliverButton(u user, e event) {
	p := &a.p[u]
	bit := uint8(1) << e.button
	if !e.down {
		a.mu.Lock()
		live := p.buttons&bit != 0
		p.buttons &^= bit
		c := a.carry
		a.mu.Unlock()
		if live {
			a.moveReal(e.pt)
			carrying := u == remote && c != nil && c.started
			if carrying {
				settled := make(chan struct{})
				go func() { a.settle(); close(settled) }()
				a.jiggle(e.pt, settled, time.Second)
			}
			win.Send(buttonInput(e.button, false))
			if carrying {
				// The cursor must stay until the files have been dropped under it.
				a.jiggle(e.pt, c.done, 800*time.Millisecond)
			}
		}
		return
	}
	if time.Since(e.at) > staleClick {
		return
	}
	// A click brings its own window forward, except on windows that never take
	// focus; there the person's keyboard must stay where it was.
	root := win.RootAt(e.pt)
	if !a.takeFocus(u, root == p.fg || win.NoActivate(root)) || !a.takeCursor(u, true) {
		return
	}
	a.mu.Lock()
	p.buttons |= bit
	p.clickPt, p.clickAt, p.clickFg = e.pt, time.Now(), win.Foreground()
	a.mu.Unlock()
	a.moveReal(e.pt)
	win.Send(buttonInput(e.button, true))
}

// deliverGrab picks up the files the remote person has brought.
func (a *arbiter) deliverGrab(e event) {
	a.mu.Lock()
	c := a.carry
	ok := c != nil && c.ready && !c.started && a.present
	a.mu.Unlock()
	if !ok {
		return
	}
	if !a.takeCursor(remote, true) {
		a.endCarry()
		return
	}
	a.moveReal(e.pt)
	moving := make(chan struct{})
	ok = c.drag(e.pt, func() {
		a.mu.Lock()
		a.p[remote].buttons |= 1
		c.started = true
		a.mu.Unlock()
		win.Send(buttonInput(0, true))
		go a.jiggle(e.pt, moving, time.Second)
	})
	close(moving)
	if !ok {
		log.Print("prevlačenje fajlova nije uspelo, probaj Ctrl+C i Ctrl+V")
		a.endCarry()
		return
	}
	// A small movement shows the files to the window under the cursor, in case
	// the person has let go already.
	a.jiggle(e.pt, nil, 50*time.Millisecond)
}

// jiggle moves the cursor back and forth by one pixel, because a drag only goes
// on when the mouse moves. It ends at pt, when done is closed or time is up.
func (a *arbiter) jiggle(pt win.Point, done <-chan struct{}, limit time.Duration) {
	for i, end := int32(1), time.Now().Add(limit); time.Now().Before(end); i++ {
		win.Send(win.MoveTo(win.Point{X: pt.X - i%2, Y: pt.Y}, win.Tag))
		select {
		case <-done:
			end = time.Time{}
		case <-time.After(20 * time.Millisecond):
		}
	}
	win.Send(win.MoveTo(pt, win.Tag))
}

// endCarry gives up the files without dropping them anywhere.
func (a *arbiter) endCarry() {
	a.mu.Lock()
	c := a.carry
	a.mu.Unlock()
	if c == nil {
		return
	}
	if c.started {
		a.release(remote) // ends the drag first
	} else {
		a.unhand()
	}
	a.mu.Lock()
	if a.carry == c {
		a.carry = nil
	}
	a.mu.Unlock()
	a.redraw()
}

// scrollInPlace scrolls for the remote person without the real cursor, so that
// it does not jump back and forth while the local person is moving it.
func (a *arbiter) scrollInPlace(e event) bool {
	a.mu.Lock()
	l, held := &a.p[local], a.p[remote].held
	busy := a.cursorOwner == local && !a.away && (l.buttons != 0 || time.Since(l.lastMove) < cursorIdle)
	ctrl, shift := has(held, 0xA2) || has(held, 0xA3), has(held, 0xA0) || has(held, 0xA1)
	a.mu.Unlock()
	return busy && win.PostWheel(e.pt, e.wheel, e.horiz, ctrl, shift)
}

// takeCursor lends the real cursor to u. Without force the remote person only
// gets it while the local mouse is resting.
func (a *arbiter) takeCursor(u user, force bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cursorOwner == u {
		return !(u == local && a.away)
	}
	o := &a.p[u.other()]
	if o.buttons != 0 || u == local && a.away {
		return false
	}
	if !force && u == remote && !a.away && time.Since(o.lastMove) < cursorIdle {
		return false
	}
	a.cursorOwner = u
	a.redraw()
	return true
}

func (a *arbiter) moveReal(pt win.Point) {
	from := win.CursorPos()
	if from == pt {
		return
	}
	a.mu.Lock()
	a.warps[a.warpNext%len(a.warps)] = warp{from, time.Now()}
	a.warpNext++
	a.mu.Unlock()
	win.Send(win.MoveTo(pt, win.Tag))
}

// takeFocus gives u the keyboard. With restore, the window u was working in is
// brought back first. It returns false if input must not be delivered.
func (a *arbiter) takeFocus(u user, restore bool) bool {
	a.mu.Lock()
	if a.focusOwner == u {
		a.mu.Unlock()
		return true
	}
	o := &a.p[u.other()]
	p := &a.p[u]
	if u == remote && restore && p.fg != 0 && !win.IsWindow(p.fg) {
		// Their window is gone. They have to click somewhere first, or their
		// text would land in the local person's window.
		a.mu.Unlock()
		return false
	}
	a.focusOwner = u // from here on the hook queues the local person's keys
	a.swaps++
	clickPt, clickAt, clickFg, passed := o.clickPt, o.clickAt, o.clickFg, o.passed
	o.passed, o.clickAt = event{}, time.Time{}
	a.mu.Unlock()

	// A key the hook has just let through may still be on its way, and the window
	// may not have read it yet. Letting go of Shift before that would turn a
	// capital into a small letter.
	if passed.vk != 0 {
		for end := passed.at.Add(passing); win.KeyIsDown(int(passed.vk)) != passed.down && time.Now().Before(end); {
			time.Sleep(500 * time.Microsecond)
		}
	}
	win.WaitRead(readTimeout)
	a.release(u.other())
	// A recent click may not have brought its window forward yet.
	var late win.HWND
	if left := slowClick - time.Since(clickAt); left > 0 {
		if root := win.RootAt(clickPt); root != 0 && !win.NoActivate(root) {
			late = awaitClick(clickFg, root, min(left, slowWait), win.Foreground, win.HasRead)
		}
	}
	fg, focus := win.Foreground(), win.FocusedControl()
	if late != 0 {
		fg, focus = late, 0
	}
	// If their field could not be restored last time and nothing changed since,
	// the field they really want is still the remembered one.
	if fg != o.fg || focus != o.missed || focus == 0 {
		o.focus = focus
	}
	o.fg, o.missed = fg, 0

	ok := true
	if restore && win.IsWindow(p.fg) {
		if ok = win.Activate(p.fg, 150*time.Millisecond); !ok {
			log.Printf("prozor %q nije mogao da dobije fokus", win.Title(p.fg))
		} else if win.IsWindow(p.focus) {
			p.missed = restoreField(p.fg, p.focus)
		}
	}
	if !ok {
		a.mu.Lock()
		a.focusOwner = u.other()
		a.mu.Unlock()
		a.pressModifiers(u.other())
		return false
	}
	a.pressModifiers(u)
	return true
}

const (
	slowClick = 2 * time.Second        // a window may take this long to come forward
	slowWait  = 400 * time.Millisecond // but the other person does not wait longer than this
)

// awaitClick waits until a click on window root has had its effect. before was
// in front at the time of the click. A program that is busy, or has only just
// started, comes forward late. Whoever looked too early would believe that the
// person works in the old window, and send all their letters there. So if the
// window has still not read the click, awaitClick returns it, and otherwise 0.
// While one window gives way to the next, Windows says for a moment, or for as
// long as the next one is busy, that nothing is in front. That is not an answer.
func awaitClick(before, root win.HWND, limit time.Duration, front func() win.HWND, read func(win.HWND, time.Duration) bool) win.HWND {
	changed := func() bool { now := front(); return now != 0 && (now != before || now == root) }
	if changed() {
		return 0
	}
	if !read(root, limit) {
		if changed() {
			return 0
		}
		return root
	}
	// It has read the click, so it is on its way, or does not want to come.
	for end := time.Now().Add(15 * time.Millisecond); !changed() && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if front() == 0 {
		return root
	}
	return 0
}

// restoreField puts the caret back in the field the person was in, because not
// every program does that itself. A program may still be busy becoming active
// and move the caret afterwards, so the result is checked once it has caught up.
// It returns zero, or the control that has the focus instead.
func restoreField(window, field win.HWND) win.HWND {
	var now win.HWND
	for range 4 {
		win.Settle(window)
		if now = win.FocusedControl(); now == field {
			return 0
		}
		win.FocusControl(field)
	}
	win.Settle(window)
	if now = win.FocusedControl(); now == field {
		return 0
	}
	return now
}

// release lets go of every key and button Windows sees as down for u.
func (a *arbiter) release(u user) {
	a.mu.Lock()
	p := &a.p[u]
	keys, buttons := p.live, p.buttons
	p.live, p.buttons = map[uint16]event{}, 0
	carrying := u == remote && a.carry != nil && a.carry.started
	a.mu.Unlock()
	if carrying {
		a.unhand() // or letting go of the button would drop the files
	}
	for _, e := range keys {
		a.keyUp(e)
	}
	for b := uint8(0); b < 5; b++ {
		if buttons&(1<<b) != 0 {
			win.Send(buttonInput(b, false))
		}
	}
}

// pressModifiers restores Shift, Ctrl and so on if u is still holding them.
func (a *arbiter) pressModifiers(u user) {
	a.mu.Lock()
	p := &a.p[u]
	var in []win.Input
	for vk, e := range p.held {
		if isModifier(vk) && !has(p.live, vk) {
			p.live[vk] = e
			in = append(in, keyInput(e, false))
		}
	}
	a.mu.Unlock()
	win.Send(in...)
}

func (a *arbiter) keyUp(e event) {
	if opensMenu(e.vk) {
		// Stops Windows from opening a menu because Alt or Win was pressed alone.
		// A real, undisturbed tap is still recognised by the key-up below when
		// nothing was released early.
		if a.interrupted(e) {
			win.Send(win.Key(win.VKMarker, 0, 0, win.Tag), win.Key(win.VKMarker, 0, win.KeyUp, win.Tag))
		}
	}
	win.Send(keyInput(e, true))
}

// interrupted reports whether a key is let go by us rather than by the person.
func (a *arbiter) interrupted(e event) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return has(a.p[local].held, e.vk) || has(a.p[remote].held, e.vk)
}

func keyInput(e event, up bool) win.Input {
	var f uint32
	if e.ext {
		f |= win.KeyExtended
	}
	if up {
		f |= win.KeyUp
	}
	return win.Key(e.vk, e.scan, f, win.Tag)
}

func buttonInput(b uint8, down bool) win.Input {
	flags := [5][2]uint32{
		{win.MouseLeftUp, win.MouseLeftDown}, {win.MouseRightUp, win.MouseRightDown}, {win.MouseMiddleUp, win.MouseMiddleDown},
		{win.MouseXUp, win.MouseXDown}, {win.MouseXUp, win.MouseXDown},
	}
	i, data := 0, uint32(0)
	if down {
		i = 1
	}
	if b >= 3 {
		data = uint32(b - 2)
	}
	return win.Mouse(0, 0, data, flags[b][i], win.Tag)
}

type cursorView struct {
	remotePos, localPos   win.Point
	showRemote, showLocal bool
	carrying              string  // what the remote person brings
	see                   [2]bool // circles around their mouse
}

func (a *arbiter) view() cursorView {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := cursorView{
		remotePos: a.p[remote].pos, localPos: a.p[local].pos,
		showRemote: a.present,
		showLocal:  (a.present || a.through) && !a.away && a.cursorOwner == remote,
	}
	if a.carry != nil {
		v.carrying = a.carry.label
	}
	for u := range a.see {
		v.see[u] = a.see[u].on && time.Since(a.see[u].at) < seeLimit
	}
	v.see[local] = v.see[local] && !a.away
	v.see[remote] = v.see[remote] && a.present
	return v
}

// stop releases everything both people hold, before the program exits.
func (a *arbiter) stop() {
	done := make(chan struct{})
	a.mu.Lock()
	a.do(local, func() { a.release(local); a.release(remote); close(done) })
	a.mu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

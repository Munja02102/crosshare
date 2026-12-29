package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

	"crosshare/internal/win"
)

// Showing a window on the other computer.
//
// A window that is dragged over the edge stays where it runs. The other
// computer shows a live picture of it, and what people do in that picture comes
// back and is delivered like the input of a guest (arbiter.windowInput).
//
// Everything that costs something, which is the graphics card, the precise
// timer and the third connection, belongs to a helper: a second copy of the
// program (see mirror_helper.go). It is started when the first window crosses
// and ends when the last one has gone back, so until then nothing is running.

// winOrder is an order or a piece of news about one window. The two computers
// send it to each other, and the program and its helper do the same.
//
// From the computer that has the window: open, closed, title, grab, min, max.
// From the one that shows it: close, home, size, release, again.
// From either: dial, when only the other one can make the third connection, and
// soon, when a window may be on its way.
type winOrder struct {
	Do     string
	ID     uint32  `json:",omitempty"`
	W, H   int32   `json:",omitempty"` // of the picture
	X, Y   int32   `json:",omitempty"` // where the window is held, or its place
	Title  string  `json:",omitempty"`
	Own    bool    `json:",omitempty"` // the person who carries it belongs to the sender
	Name   string  `json:",omitempty"` // only for the helper, like the rest
	Color  [3]byte `json:",omitzero"`
	Window uint64  `json:",omitempty"`
	Alone  bool    `json:",omitempty"` // nobody carries it, so it belongs in the middle
}

// Messages between the program and its helper. Pictures use the numbers from
// vidPicture on, and pass through the program to the other computer unread.
const (
	mirOrder = 1
	mirInput = 3

	vidPicture = 40 // number of the window, 1 if a new film starts, size, H.264
	vidTaken   = 41 // number: the picture has been shown
	vidPopups  = 42 // number, list of open menus and dialogs
	vidPopup   = 43 // number, which one, size, packed pixels
	vidShape   = 44 // number, cursor
)

const (
	maxWindowSide = 8192
	windowInSize  = 12 + inputSize
)

// outWindow is a window of this computer that the other one shows.
type outWindow struct {
	id      uint32
	hwnd    win.HWND
	home    win.Rect // where it was
	top     bool     // it always stays in front
	origin  win.Point
	buttons uint8
	title   string
	watched bool
	woken   time.Time
}

// inWindow is a window of the other computer that is shown here.
type inWindow struct {
	id   uint32
	hwnd win.HWND // of the picture
	w, h int32

	title string
}

// shownWindow is a window that is being shown on the other computer than its own,
// for the settings window.
type shownWindow struct {
	ID    uint32 `json:"id"`
	Title string `json:"title"`
	Mine  bool   `json:"mine"` // it belongs to this computer
}

type mirrors struct {
	arb   *arbiter
	link  *link
	guest func() (name string, color [3]byte)
	start func() *exec.Cmd // the helper

	mu     sync.Mutex
	on     bool      // allowed by the settings
	able   bool      // the other computer can and may do this too
	warm   time.Time // until then the helper may wait for a window
	out    map[uint32]*outWindow
	in     map[uint32]*inWindow
	helper *mirrorPipe
}

func newMirrors(a *arbiter, l *link, guest func() (string, [3]byte)) *mirrors {
	m := &mirrors{arb: a, link: l, guest: guest, on: true, out: map[uint32]*outWindow{}, in: map[uint32]*inWindow{}}
	m.start = func() *exec.Cmd {
		exe, _ := os.Executable()
		c := exec.Command(exe, "-mirror")
		c.Env = append(os.Environ(), "CROSSHARE_MIRROR=1") // the same for the tests' own program
		return c
	}
	l.onVideo = m.video
	a.near = m.nearing
	a.pull = m.pulled
	a.frame = m.frameClick
	return m
}

func (m *mirrors) tell(o winOrder) {
	b, _ := json.Marshal(o)
	m.link.input(frame{msgWindow, b})
}

// allow turns the whole thing on or off. Windows that are already over there
// stay until somebody takes them back.
func (m *mirrors) allow(on bool) {
	m.mu.Lock()
	m.on = on
	m.mu.Unlock()
	m.connected()
}

func (m *mirrors) connected() {
	m.mu.Lock()
	b := byte(0)
	if m.on {
		b = 1
	}
	m.mu.Unlock()
	m.link.input(frame{msgWindows, []byte{b}})
}

func (m *mirrors) otherIsAble(on bool) { m.mu.Lock(); defer m.mu.Unlock(); m.able = on }

// disconnected gives everybody their windows back.
func (m *mirrors) disconnected() {
	m.mu.Lock()
	m.able, m.warm = false, time.Time{}
	out := m.out
	m.out, m.in = map[uint32]*outWindow{}, map[uint32]*inWindow{}
	m.mu.Unlock()
	for _, o := range out {
		o.goHome()
	}
	m.arb.windowDone()
	m.rest()
}

func (m *mirrors) busy() bool { m.mu.Lock(); defer m.mu.Unlock(); return len(m.out)+len(m.in) > 0 }

// list tells which windows have crossed, always in the same order.
func (m *mirrors) list() (out []shownWindow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.out {
		out = append(out, shownWindow{o.id, o.title, true})
	}
	for _, w := range m.in {
		out = append(out, shownWindow{w.id, w.title, false})
	}
	slices.SortFunc(out, func(a, b shownWindow) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// callBack returns a window to its own computer, wherever it is shown.
func (m *mirrors) callBack(id uint32) {
	if w := m.takeBack(id); w != nil {
		m.tell(winOrder{Do: "closed", ID: id})
		w.goHome()
		return
	}
	m.giveBack(id)
}

// rest ends the helper and the third connection if no window needs them.
func (m *mirrors) rest() {
	m.mu.Lock()
	h := m.helper
	if left := time.Until(m.warm); len(m.out)+len(m.in) > 0 || h == nil {
		h = nil
	} else if left > 0 {
		h = nil
		time.AfterFunc(left+10*time.Millisecond, m.rest)
	} else {
		m.helper = nil
	}
	m.mu.Unlock()
	if h != nil {
		h.close()
		m.link.closeVideo()
	}
}

// ---- leaving this computer ----

// nearing gets everything ready when a window is dragged near the edge, so that
// its picture appears sooner over there. If it does not cross, all of it ends a
// few seconds later.
func (m *mirrors) nearing(pt win.Point) {
	m.mu.Lock()
	ok := m.on && m.able
	m.mu.Unlock()
	if ok && win.MovingWindow(pt) != 0 {
		m.prepare()
		m.tell(winOrder{Do: "soon"})
	}
}

func (m *mirrors) prepare() {
	m.wake()
	m.dial()
	m.mu.Lock()
	m.warm = time.Now().Add(4 * time.Second)
	m.mu.Unlock()
	time.AfterFunc(4100*time.Millisecond, m.rest)
}

// push runs when somebody pushes the edge while the window under their hand is
// being moved. It reports whether there was such a window.
func (m *mirrors) push(pt win.Point) bool {
	h := win.MovingWindow(pt)
	if h == 0 {
		return false
	}
	m.mu.Lock()
	for _, w := range m.in {
		if w.hwnd == h {
			m.mu.Unlock()
			m.sendHome(w, pt, true)
			return true
		}
	}
	ok := m.on && m.able && len(m.out) < 8
	for _, o := range m.out {
		ok = ok && o.hwnd != h
	}
	m.mu.Unlock()
	if !ok {
		return true
	}
	r := win.FrameBounds(h)
	o := &outWindow{id: rand.Uint32()>>1 + 1, hwnd: h, home: r, top: win.OnTop(h), title: win.Title(h)}
	screen := win.VirtualScreen()
	inward := win.Point{X: min(max(pt.X, screen.Left+150), screen.Right-150), Y: min(max(pt.Y, screen.Top+150), screen.Bottom-150)}
	order := winOrder{Do: "open", ID: o.id, W: r.Right - r.Left, H: r.Bottom - r.Top, X: pt.X - r.Left, Y: pt.Y - r.Top, Title: o.title}
	if !m.arb.carryOver(
		func() { win.Send(win.MoveTo(inward, win.Tag)) }, // or Windows would fit the window to the edge
		func() {
			for end := time.Now().Add(300 * time.Millisecond); win.MovingWindow(win.CursorPos()) == h && time.Now().Before(end); {
				time.Sleep(2 * time.Millisecond)
			}
			// It must be all on the screen, because the rest could not be seen
			// or clicked, but it can be behind everything else.
			win.FitOnScreen(h, win.FrameBounds(h))
			m.mu.Lock()
			o.home = win.FrameBounds(h)
			m.mu.Unlock()
			win.SetPos(h, win.Bottom, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE)
		},
		func() { m.tell(order) }) {
		return true
	}
	m.send(o)
	return true
}

// toss moves the window of person u to the other screen without the mouse, or
// brings it back if it is there already. It says what has happened.
func (m *mirrors) toss(u user, h win.HWND) string {
	m.mu.Lock()
	var back uint32
	for _, w := range m.in {
		if w.hwnd == h {
			back = w.id
		}
	}
	for _, o := range m.out {
		if o.hwnd == h {
			back = o.id
		}
	}
	on, able, full := m.on, m.able, len(m.out) >= 8
	m.mu.Unlock()
	switch {
	case back != 0:
		m.callBack(back)
		return "Prozor je vraćen"
	case !win.CanMove(h):
		return "Ovaj prozor ne može da pređe"
	case !on:
		return "Prelazak prozora je isključen u Podešavanjima"
	case !able:
		return "Drugi računar sada ne može da primi prozor"
	case full:
		return "Već je osam prozora na drugom računaru"
	}
	m.prepare()
	o := &outWindow{id: rand.Uint32()>>1 + 1, hwnd: h, top: win.OnTop(h), title: win.Title(h)}
	win.FitOnScreen(h, win.FrameBounds(h))
	r := win.FrameBounds(h)
	o.home = r
	win.SetPos(h, win.Bottom, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE)
	m.arb.turnFrom(u, h)
	m.tell(winOrder{Do: "open", ID: o.id, W: r.Right - r.Left, H: r.Bottom - r.Top, X: (r.Right - r.Left) / 2, Y: 10, Title: o.title, Alone: true})
	m.send(o)
	return "Prozor je na drugom ekranu"
}

// send starts filming a window that the other computer already expects.
func (m *mirrors) send(o *outWindow) {
	m.mu.Lock()
	m.out[o.id] = o
	m.mu.Unlock()
	m.wake()
	m.dial()
	m.watch()
}

func (m *mirrors) dial() {
	if !m.link.openVideo() {
		m.tell(winOrder{Do: "dial"})
	}
}

// watch lets the helper film everything that is not being filmed yet.
func (m *mirrors) watch() {
	if !m.link.hasVideo() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.out {
		if !o.watched && m.helper != nil {
			o.watched = true
			m.helper.order(winOrder{Do: "watch", ID: o.id, Window: uint64(o.hwnd)})
		}
	}
}

// goHome puts a window back where it was before it was shown elsewhere.
func (o *outWindow) goHome() {
	if win.IsWindow(o.hwnd) {
		win.FitOnScreen(o.hwnd, o.home)
		win.Raise(o.hwnd, o.top)
	}
}

// takeBack forgets a window of ours that was shown over there.
func (m *mirrors) takeBack(id uint32) *outWindow {
	m.mu.Lock()
	o := m.out[id]
	delete(m.out, id)
	if o != nil && m.helper != nil {
		m.helper.order(winOrder{Do: "unwatch", ID: id})
	}
	m.mu.Unlock()
	if o != nil {
		m.arb.windowDone()
		m.rest()
	}
	return o
}

// broughtHome lets a window follow the person who has carried it back.
func (m *mirrors) broughtHome(w winOrder) {
	o := m.takeBack(w.ID)
	if o == nil || !win.IsWindow(o.hwnd) {
		return
	}
	outer, seen := win.WindowRect(o.hwnd), win.FrameBounds(o.hwnd)
	x := min(max(w.X, 20), max(seen.Right-seen.Left-20, 20)) + seen.Left - outer.Left
	y := min(max(w.Y, 8), 20) + seen.Top - outer.Top
	who := local
	if w.Own {
		who = remote
	}
	end := func() {
		win.Raise(o.hwnd, o.top)
		win.FitOnScreen(o.hwnd, win.FrameBounds(o.hwnd))
	}
	m.arb.holdWindow(who, func(p win.Point) {
		win.SetPos(o.hwnd, win.Topmost, p.X-x, p.Y-y, 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_ASYNC)
	}, end, end)
}

// ---- arriving here ----

// opened shows a window the other computer has sent.
func (m *mirrors) opened(o winOrder) {
	if o.W < 1 || o.H < 1 || o.W > maxWindowSide || o.H > maxWindowSide {
		return
	}
	m.mu.Lock()
	if m.in[o.ID] != nil || len(m.in) >= 8 {
		m.mu.Unlock()
		return
	}
	w := &inWindow{id: o.ID, w: o.W, h: o.H, title: cut(o.Title)}
	m.in[o.ID] = w
	m.mu.Unlock()
	m.wake()
	gx, gy := min(max(o.X, 0), o.W), min(max(o.Y, 0), o.H)
	m.arb.mu.Lock()
	at := m.arb.p[remote].pos
	m.arb.mu.Unlock()
	if o.Alone {
		area := win.WorkArea(win.Point{})
		at = win.Point{X: (area.Left+area.Right-o.W)/2 + gx, Y: max((area.Top+area.Bottom-o.H)/2, area.Top) + gy}
	}
	name, color := m.guest()
	m.order(winOrder{Do: "show", ID: o.ID, W: o.W, H: o.H, X: at.X - gx, Y: at.Y - gy, Title: cut(o.Title), Name: name, Color: color})
	if o.Alone {
		m.order(winOrder{Do: "drop", ID: o.ID})
		return
	}
	m.arb.holdWindow(remote,
		func(p win.Point) { m.order(winOrder{Do: "move", ID: o.ID, X: p.X - gx, Y: p.Y - gy}) },
		func() { m.order(winOrder{Do: "drop", ID: o.ID}) },
		func() { m.giveBack(o.ID) })
}

func cut(title string) string {
	r := []rune(title)
	return string(r[:min(len(r), 200)])
}

func (m *mirrors) order(o winOrder) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.helper != nil {
		m.helper.order(o)
	}
}

// forget removes the picture of a window. It reports whether there was one.
func (m *mirrors) forget(id uint32) bool {
	m.mu.Lock()
	w := m.in[id]
	delete(m.in, id)
	if w != nil && m.helper != nil {
		m.helper.order(winOrder{Do: "unshow", ID: id})
	}
	m.mu.Unlock()
	if w != nil {
		m.rest()
	}
	return w != nil
}

// giveBack closes the picture. The window itself goes on, over there.
func (m *mirrors) giveBack(id uint32) {
	if m.forget(id) {
		m.tell(winOrder{Do: "close", ID: id})
	}
}

// pulled runs when the guest pushes the edge with the button down.
func (m *mirrors) pulled(pt win.Point) {
	h := win.MovingWindow(win.CursorPos())
	m.mu.Lock()
	var found *inWindow
	for _, w := range m.in {
		if h != 0 && w.hwnd == h {
			found = w
		}
	}
	m.mu.Unlock()
	if found != nil {
		m.sendHome(found, pt, false)
	}
}

// sendHome lets the person who drags a picture over the edge take the window
// back to its own computer.
func (m *mirrors) sendHome(w *inWindow, pt win.Point, own bool) {
	r := win.WindowRect(w.hwnd)
	say := func() { m.tell(winOrder{Do: "home", ID: w.id, X: pt.X - r.Left, Y: pt.Y - r.Top, Own: own}) }
	ok := false
	if own {
		ok = m.arb.carryOver(func() {}, func() {}, say)
	} else {
		ok = m.arb.carryHome(say)
	}
	if ok {
		m.forget(w.id)
	}
}

// ---- messages ----

// received takes an order from the other computer.
func (m *mirrors) received(b []byte) {
	var o winOrder
	if json.Unmarshal(b, &o) != nil {
		return
	}
	m.mu.Lock()
	ours, theirs := m.out[o.ID], m.in[o.ID]
	m.mu.Unlock()
	switch {
	case o.Do == "dial":
		m.link.openVideo()
	case o.Do == "soon":
		m.mu.Lock()
		on := m.on
		m.mu.Unlock()
		if on {
			m.prepare()
		}
	case o.Do == "open":
		m.opened(o)
	case theirs != nil && o.Do == "closed":
		m.forget(o.ID)
	case theirs != nil && (o.Do == "title" || o.Do == "grab" || o.Do == "min" || o.Do == "max"):
		if o.Do == "title" {
			m.mu.Lock()
			theirs.title = cut(o.Title)
			m.mu.Unlock()
		}
		m.order(winOrder{Do: o.Do, ID: o.ID, Title: cut(o.Title)})
	case ours != nil && o.Do == "close":
		if w := m.takeBack(o.ID); w != nil {
			w.goHome()
		}
	case ours != nil && o.Do == "home":
		m.broughtHome(o)
	case ours != nil && o.Do == "size" && o.W >= 50 && o.H >= 50 && o.W <= maxWindowSide && o.H <= maxWindowSide:
		// Not on this thread, because the window's program may be slow.
		go func() {
			win.Unzoom(ours.hwnd)
			r := win.FrameBounds(ours.hwnd)
			win.FitOnScreen(ours.hwnd, win.Rect{Left: r.Left, Top: r.Top, Right: r.Left + o.W, Bottom: r.Top + o.H})
		}()
	case ours != nil && o.Do == "release":
		m.mu.Lock()
		ours.buttons = 0
		m.mu.Unlock()
		m.arb.windowDone()
	case ours != nil && o.Do == "again":
		m.order(o)
	}
}

// received input: the number of the window, a place in its picture, the event.
func (m *mirrors) input(b []byte) {
	if len(b) != windowInSize || !validInput(b[12:]) {
		return
	}
	e := decodeInput(b[12:])
	m.mu.Lock()
	o := m.out[binary.BigEndian.Uint32(b)]
	if o == nil {
		m.mu.Unlock()
		return
	}
	if o.buttons == 0 { // while a button is down, the window itself may move
		r := win.FrameBounds(o.hwnd)
		o.origin = win.Point{X: r.Left, Y: r.Top}
	}
	if e.kind == evButton {
		if e.down {
			o.buttons |= 1 << e.button
		} else {
			o.buttons &^= 1 << e.button
		}
	}
	e.pt = clamp(win.Point{X: o.origin.X + int32(binary.BigEndian.Uint32(b[4:])), Y: o.origin.Y + int32(binary.BigEndian.Uint32(b[8:]))}, win.VirtualScreen())
	if time.Since(o.woken) > 500*time.Millisecond && m.helper != nil {
		o.woken = time.Now()
		m.helper.order(winOrder{Do: "active", ID: o.id})
	}
	h := o.hwnd
	m.mu.Unlock()
	m.arb.windowInput(h, e)
}

// frameClick passes on a click that is meant for the picture: on the title bar,
// or on the buttons that shrink and enlarge a window.
func (m *mirrors) frameClick(h win.HWND, part int) {
	do := map[int]string{win.HTCAPTION: "grab", win.HTMINBUTTON: "min", win.HTMAXBUTTON: "max"}[part]
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.out {
		if o.hwnd == h && do != "" {
			m.tell(winOrder{Do: do, ID: o.id})
		}
	}
}

// video takes what comes over the third connection.
func (m *mirrors) video(up bool, f frame) {
	switch {
	case up:
		m.mu.Lock()
		for _, o := range m.out {
			if o.watched && m.helper != nil { // the connection was broken
				m.helper.order(winOrder{Do: "again", ID: o.id})
			}
		}
		m.mu.Unlock()
		m.watch()
	case f.typ == 0:
		m.mu.Lock()
		need := len(m.out) > 0
		m.mu.Unlock()
		if need && m.link.session() != nil {
			time.AfterFunc(300*time.Millisecond, m.dial)
		}
	case f.typ >= vidPicture:
		m.mu.Lock()
		h := m.helper
		m.mu.Unlock()
		if h != nil {
			h.send(f)
		}
	}
}

// ---- the helper ----

type mirrorPipe struct {
	mu     sync.Mutex
	in     io.WriteCloser
	closed bool
	cmd    *exec.Cmd
}

func (p *mirrorPipe) send(f frame) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		writeFrames(p.in, f)
	}
}

func (p *mirrorPipe) order(o winOrder) {
	b, _ := json.Marshal(o)
	p.send(frame{mirOrder, b})
}

// close ends the helper, which stops when nobody talks to it any more.
func (p *mirrorPipe) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		p.in.Close()
		time.AfterFunc(2*time.Second, func() { p.cmd.Process.Kill() })
	}
}

// wake starts the helper if it is not running.
func (m *mirrors) wake() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.helper != nil {
		return
	}
	c := m.start()
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // no console
	c.Stderr = log.Writer()
	in, err := c.StdinPipe()
	if err != nil {
		log.Print(err)
		return
	}
	out, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		log.Printf("prikaz prozora nije mogao da se pokrene: %v", err)
		return
	}
	h := &mirrorPipe{in: in, cmd: c}
	m.helper = h
	go m.listen(h, out)
}

func (m *mirrors) listen(h *mirrorPipe, out io.Reader) {
	for {
		f, err := readFrame(out)
		if err != nil {
			break
		}
		switch {
		case f.typ >= vidPicture:
			m.link.video(f)
		case f.typ == mirInput:
			m.link.input(frame{msgWindowIn, f.body})
		case f.typ == mirOrder:
			var o winOrder
			if json.Unmarshal(f.body, &o) == nil {
				m.reported(o)
			}
		}
	}
	err := h.cmd.Wait()
	h.mu.Lock()
	wanted := h.closed
	h.closed = true
	h.mu.Unlock()
	if wanted {
		return
	}
	if err == nil {
		err = errors.New("kraj")
	}
	log.Printf("prikaz prozora je stao (%v), prozori su ponovo na svom računaru", err)
	m.mu.Lock()
	if m.helper == h {
		m.helper = nil
	}
	outs, ins := m.out, m.in
	m.out, m.in = map[uint32]*outWindow{}, map[uint32]*inWindow{}
	m.mu.Unlock()
	for id, o := range outs {
		m.tell(winOrder{Do: "closed", ID: id})
		o.goHome()
	}
	for id := range ins {
		m.tell(winOrder{Do: "close", ID: id})
	}
	m.arb.windowDone()
	m.link.closeVideo()
}

// reported takes the news from our own helper.
func (m *mirrors) reported(o winOrder) {
	switch o.Do {
	case "shown":
		m.mu.Lock()
		if w := m.in[o.ID]; w != nil {
			w.hwnd = win.HWND(o.Window)
		}
		m.mu.Unlock()
	case "close":
		m.giveBack(o.ID)
	case "size", "release", "again":
		m.tell(o)
	case "title":
		m.mu.Lock()
		if w := m.out[o.ID]; w != nil {
			w.title = o.Title
		}
		m.mu.Unlock()
		m.tell(o)
	case "gone", "failed":
		if w := m.takeBack(o.ID); w != nil {
			m.tell(winOrder{Do: "closed", ID: o.ID})
			if o.Do == "failed" {
				log.Printf("prozor %q ne može da se prikaže na drugom računaru: %s", win.Title(w.hwnd), o.Title)
				w.goHome()
			}
		}
	}
}

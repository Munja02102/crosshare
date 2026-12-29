package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"crosshare/internal/win"
)

// The helper that films windows of this computer (watcher) and shows those of
// the other one (shown). See mirror.go.

// quiet keeps the windows of the tests behind everything else.
var quiet = os.Getenv("CROSSHARE_MIRROR") == "quiet"

func front(h win.HWND) win.HWND {
	if quiet {
		return win.Bottom
	}
	return h
}

type mirrorHelper struct {
	outMu sync.Mutex
	out   io.Writer

	filming  sync.WaitGroup
	mu       sync.Mutex
	watchers map[uint32]*watcher
	films    map[uint32]*film
	queue    []func() // for the thread of the windows

	ui    win.HWND // gets the messages of that thread
	shown map[win.HWND]*shown
	menus map[win.HWND]*shownMenu
	byID  map[uint32]*shown
	text  texts
	k     float64 // size of everything we draw, 1 at 96 dpi
	cards chan card
}

type card struct {
	gpu *win.GPU
	err error
}

// gpu returns a connection to the graphics card. The first one is made before
// anybody asks.
func (h *mirrorHelper) gpu() (*win.GPU, error) {
	win.StartCOM()
	select {
	case c := <-h.cards:
		return c.gpu, c.err
	default:
		return win.OpenGPU()
	}
}

func (h *mirrorHelper) say(f frame) {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	writeFrames(h.out, f) // if nobody listens any more, listen ends the process
}

func (h *mirrorHelper) report(o winOrder) {
	b, _ := json.Marshal(o)
	h.say(frame{mirOrder, b})
}

// onScreen runs f on the thread of the windows.
func (h *mirrorHelper) onScreen(f func()) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.mu.Unlock()
	win.Post(h.ui, win.WM_APP, 0, 0)
}

// runMirrorHelper is the helper's process.
func runMirrorHelper(in io.Reader, out io.Writer) {
	runtime.LockOSThread()
	win.DPIAware()
	win.PrioritizeProcess()
	win.PreciseTimer(true) // ends with the process
	h := &mirrorHelper{out: out, watchers: map[uint32]*watcher{}, films: map[uint32]*film{}, shown: map[win.HWND]*shown{},
		menus: map[win.HWND]*shownMenu{}, byID: map[uint32]*shown{}, text: texts{}, k: float64(win.SystemDPI()) / 96, cards: make(chan card, 1)}
	go func() {
		runtime.LockOSThread()
		g, err := win.OpenGPU()
		if err == nil {
			win.WarmUp()
		}
		h.cards <- card{g, err}
		select {} // the thread keeps what belongs to it
	}()
	win.Class("CrosShareWindow", syscall.NewCallback(h.proc))
	h.ui = win.Create(0x80, "CrosShareWindow", "", 0x80000000, 0, 0, 0, 0, 0)
	go h.listen(in)
	win.Loop()
}

func (h *mirrorHelper) listen(in io.Reader) {
	for {
		f, err := readFrame(in)
		if err != nil {
			h.end()
		}
		if f.typ == mirOrder {
			var o winOrder
			if json.Unmarshal(f.body, &o) == nil {
				h.obey(o)
			}
			continue
		}
		if len(f.body) < 4 {
			continue
		}
		id := binary.BigEndian.Uint32(f.body)
		h.mu.Lock()
		w, m := h.watchers[id], h.films[id]
		h.mu.Unlock()
		switch {
		case f.typ == vidTaken && w != nil:
			select {
			case w.taken <- struct{}{}:
			default:
			}
		case m == nil:
		case f.typ == vidPicture && len(f.body) > 9:
			select {
			case m.packets <- f.body:
			default: // cannot happen, because pictures wait for an answer
			}
		case f.typ == vidPopups || f.typ == vidPopup || f.typ == vidShape:
			h.onScreen(func() {
				if s := h.byID[id]; s != nil {
					s.extra(f)
				}
			})
		}
	}
}

// end lets every film finish before the process does. Otherwise Windows leaves
// its yellow frame around the window for good.
func (h *mirrorHelper) end() {
	h.mu.Lock()
	for id, w := range h.watchers {
		close(w.stop)
		delete(h.watchers, id)
	}
	h.mu.Unlock()
	done := make(chan struct{})
	go func() { h.filming.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
	}
	os.Exit(0)
}

func (h *mirrorHelper) obey(o winOrder) {
	h.mu.Lock()
	w := h.watchers[o.ID]
	switch o.Do {
	case "watch":
		w = &watcher{h: h, id: o.ID, hwnd: win.HWND(o.Window), stop: make(chan struct{}), taken: make(chan struct{}, 8), again: make(chan struct{}, 1)}
		w.active.Store(time.Now().UnixNano())
		h.watchers[o.ID] = w
		h.filming.Go(w.film)
		go w.around()
	case "show": // before any picture can arrive
		h.films[o.ID] = &film{h: h, id: o.ID, packets: make(chan []byte, 16), size: make(chan [2]int32, 1), stop: make(chan struct{})}
	case "unwatch":
		if w != nil {
			close(w.stop)
			delete(h.watchers, o.ID)
		}
	}
	h.mu.Unlock()
	switch {
	case o.Do == "active" && w != nil:
		w.active.Store(time.Now().UnixNano())
	case o.Do == "again" && w != nil:
		select {
		case w.again <- struct{}{}:
		default:
		}
	case o.Do != "watch" && o.Do != "unwatch":
		h.onScreen(func() { h.display(o) })
	}
}

func numbered(id uint32, b ...byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, id), b...)
}

// ---- filming ----

// inFlight is how many pictures may be on their way at once. A second one can
// be made while the first is being shown; more would only be older when seen.
const inFlight = 2

type watcher struct {
	h      *mirrorHelper
	id     uint32
	hwnd   win.HWND
	stop   chan struct{}
	taken  chan struct{}
	again  chan struct{}
	active atomic.Int64 // when somebody last did something in it
}

func (w *watcher) film() {
	runtime.LockOSThread()
	win.PrioritizeThread(win.PriorityHigh)
	fail := func(err error) { w.h.report(winOrder{Do: "failed", ID: w.id, Title: err.Error()}) }
	g, err := w.h.gpu()
	if err != nil {
		fail(err)
		return
	}
	c, err := g.Capture(w.hwnd)
	if err != nil {
		fail(err)
		return
	}
	defer c.Close()
	var enc *win.Encoder
	var last, next *win.Picture // sent, and waiting to be sent
	var at [2]int32
	defer func() {
		if enc != nil {
			enc.Close()
		}
		last.Close()
		next.Close()
	}()
	free := inFlight
	check := time.NewTicker(200 * time.Millisecond)
	defer check.Stop()
	for {
		var ready chan struct{}
		if next != nil && free > 0 {
			if size := [2]int32{next.W, next.H}; enc == nil || size != at {
				if enc != nil {
					enc.Close()
				}
				at, free = size, inFlight
				first := true
				enc, err = g.NewEncoder(next.W, next.H, 80, func(b []byte) {
					head := numbered(w.id, 0, byte(size[0]>>8), byte(size[0]), byte(size[1]>>8), byte(size[1]))
					if first {
						first, head[4] = false, 1
					}
					w.h.say(frame{vidPicture, append(head, b...)})
				})
				if err != nil {
					enc = nil
					fail(err)
					return
				}
			}
			ready = enc.Ready
		}
		select {
		case <-w.stop:
			return
		case <-ready:
			if err := enc.Encode(next); err != nil {
				fail(err)
				return
			}
			free--
			last.Close()
			last, next = next, nil
		case <-w.taken:
			free = min(free+1, inFlight)
		case <-w.again: // the other side lost its place
			if enc != nil {
				enc.Close()
				enc = nil
			}
			if next == nil {
				next, last = last, nil
			}
			free = inFlight
		case <-c.Arrived:
			p, err := c.Next()
			if err != nil {
				fail(err)
				return
			}
			if p == nil {
				continue
			}
			if next == nil {
				if same, _ := c.Same(p, last); same {
					p.Close()
					continue
				}
			}
			next.Close()
			next = p
		case <-check.C:
			if !win.IsWindow(w.hwnd) {
				w.h.report(winOrder{Do: "gone", ID: w.id})
				return
			}
			if win.IsIconic(w.hwnd) { // nothing can be filmed then
				win.Show(w.hwnd, 4)
				win.SetPos(w.hwnd, win.Bottom, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE)
			}
		}
	}
}

// menuAt is the place of a menu or a dialog, counted from the corner of the
// window it belongs to.
type menuAt struct {
	N          uint64
	X, Y, W, H int32
}

const maxMenus = 12

// around takes care of what belongs to the window but is not a part of its
// picture: menus, dialogs, the shape of the cursor and the title. These are
// taken straight from the screen, because Windows does not film all of them and
// they are in front whenever they are used.
func (w *watcher) around() {
	runtime.LockOSThread()
	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	sums := map[uint64]uint32{}
	var list []menuAt
	title, shape := win.Title(w.hwnd), uint16(0)
	for n := 0; ; n++ {
		select {
		case <-w.stop:
			return
		case <-tick.C:
		}
		// Nobody works in it now, so nothing opens; look only now and then.
		if len(list) == 0 && n%10 != 0 && time.Since(time.Unix(0, w.active.Load())) > 2*time.Second {
			continue
		}
		if n%30 == 0 {
			if t := win.Title(w.hwnd); t != title && t != "" {
				title = t
				w.h.report(winOrder{Do: "title", ID: w.id, Title: t})
			}
		}
		o := win.FrameBounds(w.hwnd)
		popups := win.Popups(w.hwnd)
		popups = popups[max(len(popups)-maxMenus, 0):]
		var now []menuAt
		for _, p := range popups {
			now = append(now, menuAt{uint64(p.Hwnd), p.At.Left - o.Left, p.At.Top - o.Top, p.At.Right - p.At.Left, p.At.Bottom - p.At.Top})
		}
		if !slices.Equal(now, list) {
			list = now
			b, _ := json.Marshal(list)
			w.h.say(frame{vidPopups, append(numbered(w.id), b...)})
			for k := range sums {
				if !slices.ContainsFunc(list, func(m menuAt) bool { return m.N == k }) {
					delete(sums, k)
				}
			}
		}
		for i, p := range popups {
			if p.Covered {
				continue // the screen shows something that is none of their business
			}
			px := win.Grab(p.At)
			sum := crc32.ChecksumIEEE(px)
			if old, ok := sums[now[i].N]; px == nil || ok && old == sum {
				continue
			}
			sums[now[i].N] = sum
			head := binary.BigEndian.AppendUint64(numbered(w.id), now[i].N)
			head = binary.BigEndian.AppendUint16(head, uint16(now[i].W))
			head = binary.BigEndian.AppendUint16(head, uint16(now[i].H))
			w.h.say(frame{vidPopup, append(head, pack(px)...)})
		}
		s := uint16(32512)
		if win.Belongs(win.RootAt(win.CursorPos()), w.hwnd) {
			s = win.CursorShape()
		}
		if s != shape {
			shape = s
			w.h.say(frame{vidShape, binary.BigEndian.AppendUint16(numbered(w.id), s)})
		}
	}
}

func pack(b []byte) []byte {
	var out bytes.Buffer
	z, _ := flate.NewWriter(&out, flate.BestSpeed)
	z.Write(b)
	z.Close()
	return out.Bytes()
}

// unpack never makes more than n bytes.
func unpack(b []byte, n int) []byte {
	out := make([]byte, n)
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(b)), out); err != nil {
		return nil
	}
	return out
}

// ---- showing ----

// film decodes the pictures of one window on a thread of its own, so that
// moving the window never holds them up.
type film struct {
	h       *mirrorHelper
	id      uint32
	packets chan []byte
	size    chan [2]int32 // the latest size of the picture on this screen
	stop    chan struct{}
}

func (m *film) resize(w, h int32) {
	select {
	case <-m.size:
	default:
	}
	m.size <- [2]int32{w, h}
}

func (m *film) run(pic win.HWND, first func(), became func(w, h int32)) {
	runtime.LockOSThread()
	win.PrioritizeThread(win.PriorityHigh)
	g, err := m.h.gpu()
	if err != nil {
		m.h.report(winOrder{Do: "close", ID: m.id})
		return
	}
	size := <-m.size
	s, err := g.NewScreen(pic, size[0], size[1])
	if err != nil {
		m.h.report(winOrder{Do: "close", ID: m.id})
		return
	}
	defer s.Close()
	var at [2]int32
	started, lost := false, false
	for {
		select {
		case <-m.stop:
			return
		case size := <-m.size:
			s.Resize(size[0], size[1])
		case b := <-m.packets:
			w, h := int32(binary.BigEndian.Uint16(b[5:])), int32(binary.BigEndian.Uint16(b[7:]))
			fresh := b[4] == 1
			if w < 2 || h < 2 || w > maxWindowSide || h > maxWindowSide || lost && !fresh {
				continue
			}
			if at != [2]int32{w, h} {
				at = [2]int32{w, h}
				became(w, h)
			}
			err := s.Show(b[9:], w, h, fresh)
			if lost = err != nil; lost {
				m.h.report(winOrder{Do: "again", ID: m.id})
				continue
			}
			m.h.say(frame{vidTaken, numbered(m.id)})
			if !started {
				started = true
				first()
			}
		}
	}
}

// shown is one window of the other computer. Everything here belongs to the
// thread of the windows.
type shown struct {
	h          *mirrorHelper
	id         uint32
	hwnd, pic  win.HWND
	film       *film
	title      string
	name       string
	color      [3]byte
	srcW, srcH int32    // of the window over there
	at         win.Rect // of the picture, in this window
	live       bool     // the first picture is here
	shape      uint16
	buttons    uint8
	last       win.Point
	menus      map[uint64]*shownMenu
	asked      [2]int32 // the size we have asked for last
	strip      *canvas  // as it was drawn last
	stripKey   string   // what it shows
}

type shownMenu struct {
	of   *shown
	hwnd win.HWND
	at   menuAt
}

func (h *mirrorHelper) strip() int32 { return int32(34 * h.k) }
func (h *mirrorHelper) edge() int32  { return int32(4 * h.k) }

// display obeys the orders about windows that are shown here.
func (h *mirrorHelper) display(o winOrder) {
	s := h.byID[o.ID]
	if o.Do == "show" {
		h.show(o)
		return
	}
	if s == nil {
		return
	}
	switch o.Do {
	case "move":
		win.SetPos(s.hwnd, front(win.Topmost), o.X-h.edge(), o.Y-h.strip(), 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE)
	case "drop":
		s.drop()
	case "unshow":
		s.close()
	case "title":
		s.title = o.Title
		win.SetTitle(s.hwnd, o.Title)
		win.Repaint(s.hwnd)
	case "grab":
		// Somebody pressed the title bar in the picture: move this window.
		if win.KeyIsDown(1) {
			s.buttons &^= 1
			win.ReleaseCapture()
			p := win.CursorPos()
			win.Post(s.hwnd, win.WM_NCLBUTTONDOWN, win.HTCAPTION, uintptr(uint32(uint16(p.Y))<<16|uint32(uint16(p.X))))
		}
	case "min":
		win.Show(s.hwnd, 6)
	case "max":
		s.zoom()
	}
}

func (s *shown) zoom() {
	if win.Zoomed(s.hwnd) {
		win.Show(s.hwnd, 9)
	} else {
		win.Show(s.hwnd, 3)
	}
}

func (h *mirrorHelper) show(o winOrder) {
	h.mu.Lock()
	m := h.films[o.ID]
	h.mu.Unlock()
	if m == nil {
		return
	}
	s := &shown{h: h, id: o.ID, film: m, title: o.Title, name: o.Name, color: o.Color, srcW: o.W, srcH: o.H, shape: 32512, menus: map[uint64]*shownMenu{}}
	e, t := h.edge(), h.strip()
	// Without the usual frame, but with everything a window can do.
	const popup, frames, sys, minimize, maximize, clip = 0x80000000, 0x40000, 0x80000, 0x20000, 0x10000, 0x02000000
	s.hwnd = win.Create(0x40000, "CrosShareWindow", o.Title, popup|frames|sys|minimize|maximize|clip, o.X-e, o.Y-t, o.W+2*e, o.H+t+e, 0)
	if s.hwnd == 0 {
		h.report(winOrder{Do: "close", ID: o.ID})
		return
	}
	h.shown[s.hwnd], h.byID[o.ID] = s, s
	s.pic = win.Create(0, "CrosShareWindow", "", 0x40000000, e, t, o.W, o.H, s.hwnd)
	win.Post(s.hwnd, 0x80, 0, win.Icon(32, 32, arrow(s.color, 32)))
	win.Post(s.hwnd, 0x80, 1, win.Icon(32, 32, arrow(s.color, 32)))
	win.SetPos(s.hwnd, front(win.Topmost), 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW|0x20)
	s.layout()
	h.report(winOrder{Do: "shown", ID: s.id, Window: uint64(s.hwnd)})
	go m.run(s.pic, func() {
		h.onScreen(func() {
			s.live = true
			win.Show(s.pic, 8)
			win.Repaint(s.hwnd)
		})
	}, func(w, hh int32) { h.onScreen(func() { s.became(w, hh) }) })
}

func (s *shown) close() {
	close(s.film.stop)
	for _, m := range s.menus {
		s.dropMenu(m)
	}
	delete(s.h.byID, s.id)
	delete(s.h.shown, s.hwnd)
	s.h.mu.Lock()
	delete(s.h.films, s.id)
	s.h.mu.Unlock()
	win.Show(s.hwnd, 0)
	win.Destroy(s.hwnd)
}

// layout places the picture. It is never enlarged, so letters stay sharp.
func (s *shown) layout() {
	w, h := win.ClientSize(s.hwnd)
	e, t := s.h.edge(), s.h.strip()
	room := win.Rect{Left: e, Top: t, Right: max(w-e, e+1), Bottom: max(h-e, t+1)}
	if win.Zoomed(s.hwnd) {
		room = win.Rect{Top: t, Right: max(w, 1), Bottom: max(h, t+1)}
	}
	rw, rh := room.Right-room.Left, room.Bottom-room.Top
	pw, ph := s.srcW, s.srcH
	if pw > rw || ph > rh {
		k := min(float64(rw)/float64(pw), float64(rh)/float64(ph))
		pw, ph = max(int32(float64(pw)*k+.5), 1), max(int32(float64(ph)*k+.5), 1)
	}
	x, y := room.Left+(rw-pw)/2, room.Top
	at := win.Rect{Left: x, Top: y, Right: x + pw, Bottom: y + ph}
	if at != s.at {
		s.at = at
		win.SetPos(s.pic, 0, x, y, pw, ph, 0x4|win.SWP_NOACTIVATE)
		s.film.resize(pw, ph)
		s.placeMenus()
	}
	win.Repaint(s.hwnd)
}

// became runs when the window over there has a new size.
func (s *shown) became(w, h int32) {
	if w == s.srcW && h == s.srcH {
		return
	}
	s.srcW, s.srcH = w, h
	if !win.Zoomed(s.hwnd) {
		r := win.WindowRect(s.hwnd)
		work := win.WorkArea(win.Point{X: (r.Left + r.Right) / 2, Y: (r.Top + r.Bottom) / 2})
		win.SetPos(s.hwnd, 0, 0, 0, min(w+2*s.h.edge(), work.Right-work.Left), min(h+s.h.strip()+s.h.edge(), work.Bottom-work.Top), 0x4|win.SWP_NOMOVE|win.SWP_NOACTIVATE)
	}
	s.layout()
}

// drop leaves the window where the person let it go, as far as it fits.
func (s *shown) drop() {
	r := win.WindowRect(s.hwnd)
	work := win.WorkArea(win.Point{X: (r.Left + r.Right) / 2, Y: (r.Top + r.Bottom) / 2})
	w, h := min(r.Right-r.Left, work.Right-work.Left), min(r.Bottom-r.Top, work.Bottom-work.Top)
	grip := int32(160 * s.h.k) // so much of the strip has to stay in reach
	x := min(max(r.Left, work.Left+grip-w), work.Right-grip)
	y := min(max(r.Top, work.Top), work.Bottom-s.h.strip())
	if w != r.Right-r.Left || h != r.Bottom-r.Top { // too large to be moved about
		x, y = work.Left, work.Top
	}
	win.SetPos(s.hwnd, front(win.NotTopmost), x, y, w, h, win.SWP_NOACTIVATE)
	s.ask()
}

// ask makes the window over there as large as the room for its picture here.
func (s *shown) ask() {
	w, h := win.ClientSize(s.hwnd)
	e, t := s.h.edge(), s.h.strip()
	size := [2]int32{w - 2*e, h - t - e}
	if win.Zoomed(s.hwnd) {
		size = [2]int32{w, h - t}
	}
	if size != [2]int32{s.srcW, s.srcH} && size != s.asked && size[0] > 50 && size[1] > 50 {
		s.asked = size
		s.h.report(winOrder{Do: "size", ID: s.id, W: size[0], H: size[1]})
	}
}

// ---- menus and dialogs ----

func (s *shown) extra(f frame) {
	b := f.body[4:]
	switch f.typ {
	case vidShape:
		if len(b) == 2 {
			s.shape = binary.BigEndian.Uint16(b)
		}
	case vidPopups:
		var list []menuAt
		if json.Unmarshal(b, &list) != nil || len(list) > maxMenus {
			return
		}
		for n, m := range s.menus {
			if !slices.ContainsFunc(list, func(a menuAt) bool { return a.N == n }) {
				s.dropMenu(m)
			}
		}
		for _, a := range list {
			if a.W < 1 || a.H < 1 || a.W > maxWindowSide || a.H > maxWindowSide {
				continue
			}
			m := s.menus[a.N]
			if m == nil {
				// layered, no taskbar button, never active, above its window
				m = &shownMenu{of: s, hwnd: win.Create(0x80000|0x80|0x08000000, "CrosShareWindow", "", 0x80000000, 0, 0, a.W, a.H, s.hwnd)}
				s.menus[a.N], s.h.menus[m.hwnd] = m, m
			}
			m.at = a
		}
		s.placeMenus()
	case vidPopup:
		if len(b) < 12 {
			return
		}
		m := s.menus[binary.BigEndian.Uint64(b)]
		w, h := int32(binary.BigEndian.Uint16(b[8:])), int32(binary.BigEndian.Uint16(b[10:]))
		if m == nil || w < 1 || h < 1 || w > maxWindowSide || h > maxWindowSide {
			return
		}
		if px := unpack(b[12:], int(w)*int(h)*4); px != nil {
			win.SetLayered(m.hwnd, w, h, px)
			win.SetPos(m.hwnd, 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
		}
	}
}

func (s *shown) scale() float64 { return float64(s.at.Right-s.at.Left) / float64(max(s.srcW, 1)) }

func (s *shown) placeMenus() {
	corner := win.ToScreen(s.hwnd, win.Point{X: s.at.Left, Y: s.at.Top})
	for _, m := range s.menus {
		x, y := corner.X+int32(float64(m.at.X)*s.scale()), corner.Y+int32(float64(m.at.Y)*s.scale())
		win.SetPos(m.hwnd, 0, x, y, 0, 0, 0x4|win.SWP_NOSIZE|win.SWP_NOACTIVATE)
	}
}

func (s *shown) dropMenu(m *shownMenu) {
	delete(s.menus, m.at.N)
	delete(s.h.menus, m.hwnd)
	win.Destroy(m.hwnd)
}

// ---- messages of the windows ----

func (h *mirrorHelper) proc(w, m, a, l uintptr) uintptr {
	hwnd := win.HWND(w)
	if m == win.WM_APP && hwnd == h.ui {
		h.mu.Lock()
		q := h.queue
		h.queue = nil
		h.mu.Unlock()
		for _, f := range q {
			f()
		}
		return 0
	}
	if s := h.shown[hwnd]; s != nil {
		if r, ok := s.message(uint32(m), a, l); ok {
			return r
		}
	} else if v := h.menus[hwnd]; v != nil {
		if m == win.WM_MOUSEACTIVATE {
			return 3 // the keyboard stays with the window
		}
		if m == win.WM_SETCURSOR {
			win.SetCursorShape(v.of.shape)
			return 1
		}
		if v.of.mouse(hwnd, uint32(m), a, l, func(p win.Point) win.Point { return win.Point{X: p.X + v.at.X, Y: p.Y + v.at.Y} }) {
			return 0
		}
	} else if m == win.WM_NCHITTEST && hwnd != h.ui {
		return ^uintptr(0) // the picture lets the mouse through to its window
	}
	return win.DefProc(w, m, a, l)
}

// The buttons at the right end of the strip.
func (s *shown) buttonsAt() (minimize, back win.Rect) {
	w, _ := win.ClientSize(s.hwnd)
	t := s.h.strip()
	b, n := int32(104*s.h.k), int32(44*s.h.k)
	return win.Rect{Left: w - b - n, Right: w - b, Bottom: t}, win.Rect{Left: w - b, Right: w, Bottom: t}
}

func within(p win.Point, r win.Rect) bool {
	return p.X >= r.Left && p.X < r.Right && p.Y >= r.Top && p.Y < r.Bottom
}

func (s *shown) message(m uint32, a, l uintptr) (uintptr, bool) {
	switch m {
	case win.WM_NCCALCSIZE:
		return 0, true // no frame of Windows' own
	case win.WM_NCACTIVATE:
		return 1, true // and none that is drawn when it becomes active
	case win.WM_ERASEBKGND:
		return 1, true
	case win.WM_PAINT:
		s.paint()
		return 0, true
	case win.WM_NCHITTEST:
		return uintptr(s.part(win.ToClient(s.hwnd, win.Unpack(l)))), true
	case win.WM_GETMINMAXINFO:
		i := win.Ptr[win.MinMax](l)
		r := win.WindowRect(s.hwnd)
		work := win.WorkArea(win.Point{X: (r.Left + r.Right) / 2, Y: (r.Top + r.Bottom) / 2})
		i.MaxPos = win.Point{X: work.Left, Y: work.Top}
		i.MaxSize = win.Point{X: work.Right - work.Left, Y: work.Bottom - work.Top}
		i.MaxTrack = win.Point{X: maxWindowSide, Y: maxWindowSide}
		i.MinTrack = win.Point{X: int32(260 * s.h.k), Y: int32(120 * s.h.k)}
		return 0, true
	case win.WM_SIZE:
		if a == 1 { // minimized
			return 0, true
		}
		zoomed := a == 2
		s.layout()
		if zoomed {
			s.ask()
		}
		return 0, true
	case 0x0003: // moved
		s.placeMenus()
		return 0, true
	case win.WM_EXITSIZEMOVE:
		s.asked = [2]int32{}
		s.ask()
		return 0, true
	case win.WM_SETCURSOR:
		if uint32(l)&0xFFFF == win.HTCLIENT && within(win.ToClient(s.hwnd, win.CursorPos()), s.at) {
			win.SetCursorShape(s.shape)
			return 1, true
		}
		return 0, false
	case win.WM_KILLFOCUS:
		s.buttons = 0
		s.h.report(winOrder{Do: "release", ID: s.id})
		return 0, true
	case win.WM_CLOSE:
		s.h.report(winOrder{Do: "close", ID: s.id})
		return 0, true
	case win.WM_KEYDOWN, win.WM_KEYUP, win.WM_SYSKEYDOWN, win.WM_SYSKEYUP:
		scan, ext := uint16(l>>16)&0xFF, l>>24&1 != 0
		s.send(win.Point{}, event{kind: evKey, down: m == win.WM_KEYDOWN || m == win.WM_SYSKEYDOWN, vk: win.SideKey(uint16(a), scan, ext), scan: scan, ext: ext})
		return 0, true
	case win.WM_CHAR, win.WM_SYSCHAR:
		return 0, true
	case win.WM_LBUTTONDOWN:
		p := win.Unpack(l)
		small, back := s.buttonsAt()
		switch {
		case within(p, back):
			s.h.report(winOrder{Do: "close", ID: s.id})
			return 0, true
		case within(p, small):
			win.Show(s.hwnd, 6)
			return 0, true
		}
	}
	return 0, s.mouse(s.hwnd, m, a, l, func(p win.Point) win.Point {
		k := s.scale()
		return win.Point{X: int32(float64(p.X-s.at.Left) / k), Y: int32(float64(p.Y-s.at.Top) / k)}
	})
}

// part says what lies at a point of the window.
func (s *shown) part(p win.Point) int {
	w, h := win.ClientSize(s.hwnd)
	if !win.Zoomed(s.hwnd) {
		e, c := s.h.edge(), int32(16*s.h.k)
		left, right, top, bottom := p.X < e, p.X >= w-e, p.Y < e, p.Y >= h-e
		if left || right || top || bottom { // the numbers are those of Windows
			nl, nr := p.X < c, p.X >= w-c
			switch {
			case p.Y < c && nl:
				return 13
			case p.Y < c && nr:
				return 14
			case p.Y >= h-c && nl:
				return 16
			case p.Y >= h-c && nr:
				return 17
			case left:
				return 10
			case right:
				return 11
			case top:
				return 12
			}
			return 15
		}
	}
	small, back := s.buttonsAt()
	if p.Y < s.h.strip() && !within(p, small) && !within(p, back) {
		return win.HTCAPTION
	}
	return win.HTCLIENT
}

// mouse passes on what happens over the picture. place turns a point of the
// window into one of the window over there.
func (s *shown) mouse(h win.HWND, m uint32, a, l uintptr, place func(win.Point) win.Point) bool {
	e := event{}
	p := win.Unpack(l)
	switch m {
	case win.WM_MOUSEMOVE:
		e.kind = evMove
	case win.WM_LBUTTONDOWN, win.WM_LBUTTONUP, 0x0203:
		e = event{kind: evButton, down: m != win.WM_LBUTTONUP}
	case win.WM_RBUTTONDOWN, win.WM_RBUTTONUP, 0x0206:
		e = event{kind: evButton, button: 1, down: m != win.WM_RBUTTONUP}
	case win.WM_MBUTTONDOWN, win.WM_MBUTTONUP, 0x0209:
		e = event{kind: evButton, button: 2, down: m != win.WM_MBUTTONUP}
	case win.WM_XBUTTONDOWN, win.WM_XBUTTONUP, 0x020D:
		n := uint8(a >> 16)
		if n != 1 && n != 2 {
			return false
		}
		e = event{kind: evButton, button: 2 + n, down: m != win.WM_XBUTTONUP}
	case win.WM_MOUSEWHEEL, win.WM_MOUSEHWHEEL:
		e = event{kind: evWheel, wheel: int32(int16(a >> 16)), horiz: m == win.WM_MOUSEHWHEEL}
		p = win.ToClient(h, p) // these count from the corner of the screen
	default:
		return false
	}
	over := h != s.hwnd || within(p, s.at)
	bit := uint8(1) << e.button
	switch {
	case e.kind == evButton && e.down:
		if !over {
			return true
		}
		if s.buttons == 0 {
			win.TakeMouse(h) // so that the button is seen to come up anywhere
		}
		s.buttons |= bit
	case e.kind == evButton:
		if s.buttons&bit == 0 {
			return true
		}
		if s.buttons &^= bit; s.buttons == 0 {
			defer win.ReleaseCapture()
		}
	case !over && s.buttons == 0:
		return true
	}
	q := place(p)
	if e.kind == evMove {
		if q == s.last {
			return true // Windows repeats itself when windows change
		}
		s.last = q
	}
	s.send(q, e)
	return true
}

func (s *shown) send(p win.Point, e event) {
	b := binary.BigEndian.AppendUint32(numbered(s.id), uint32(p.X))
	b = binary.BigEndian.AppendUint32(b, uint32(p.Y))
	s.h.say(frame{mirInput, append(b, encodeInput(e)...)})
}

// ---- looks ----

// paint draws the strip in the colour of the person whose window this is, and,
// until the first picture arrives, a poster with the name of the window.
func (s *shown) paint() {
	w, h := win.ClientSize(s.hwnd)
	t := s.h.strip()
	tall := t
	if !s.live {
		tall = min(h, t+int32(190*s.h.k))
	}
	// Windows asks for it again and again while the window is moved about.
	if key := fmt.Sprint(w, tall, s.live, s.title); s.strip == nil || s.stripKey != key {
		s.strip, s.stripKey = stripPicture(s.h.text, int(max(w, 1)), int(max(tall, 1)), s.h.k, s.name, s.title, s.color, !s.live), key
	}
	c := s.strip
	win.Paint(s.hwnd, int32(c.w), int32(c.h), c.px, s.color)
}

func stripPicture(t texts, w, h int, k float64, name, title string, color [3]byte, poster bool) *canvas {
	c := newCanvas(w, h)
	c.round(-9, -9, float64(w)+18, float64(h)+18, 0, color)
	on := ink(color)
	strip, wide := 34*k, float64(w)
	back := wide - 104*k
	c.round(back, -9, 104*k+9, strip+9, 0, black)
	// An arrow that leads home, then the word.
	c.fill(back+14*k, 0, back+32*k, strip, polygon([][2]float64{{back + 14*k, 17 * k}, {back + 24*k, 9 * k}, {back + 24*k, 14.5 * k}, {back + 32*k, 14.5 * k}, {back + 32*k, 19.5 * k}, {back + 24*k, 19.5 * k}, {back + 24*k, 25 * k}}), nil, color)
	c.text(t, back+40*k, 4*k, "VRATI", faceSign, 23*k, 60*k, 0, white)
	c.fill(back-30*k, 0, back-14*k, strip, func(x, y float64) float64 { return max(back-30*k-x, x-back+14*k, 20*k-y, y-23*k) }, nil, on)
	x := 12 * k
	room := back - 44*k - x
	if name != "" && room > 40*k {
		x += c.text(t, x, 4*k, strings.ToUpper(name), faceSign, 23*k, room*.4, 0, on) + 10*k
	}
	if left := back - 52*k - x; left > 30*k {
		c.text(t, x, 8*k, fit(t, title, faceText, 14*k, left), faceText, 14*k, left, 0, on)
	}
	if poster {
		c.text(t, 24*k, 60*k, strings.ToUpper(fit(t, title, faceSign, 100*k, wide*1.6)), faceSign, 100*k, wide-48*k, 0, on)
	}
	return c
}

// fit shortens a text until it fits.
func fit(t texts, s, face string, size, room float64) string {
	r := []rune(s)
	if len(r) == 0 || float64(t.get(s, face, int(size+.5)).w) <= room && len(r) < 150 {
		return s
	}
	n := win.TextFit(string(r[:min(len(r), 150)]), face, int(size+.5), int(room)-t.get("…", face, int(size+.5)).w)
	return strings.TrimRight(string(r[:min(n, len(r))]), " ") + "…"
}

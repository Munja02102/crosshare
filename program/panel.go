package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"syscall"
	"time"

	"crosshare/internal/win"
)

// The panel opens above the clock when the tray icon is clicked. The program
// draws it itself, so it is there at once. Its upper part shows the same two
// monitors and the bridge between them as the settings window, alive while the
// panel is open.

type panelState struct {
	live
	Name      string // mine
	Version   string // mine
	My, Their [3]byte
	PeerRight bool
}

type panelActions struct {
	versions, settings, copied, console, stop func()
	pause                                     func(on bool)
}

const (
	panelW    = 348.0 // in units of 1/96 inch, like all sizes here
	panelH    = 452.0
	panelMap  = 160.0 // the part with the monitors
	panelTick = 10    // milliseconds between pictures; Windows makes it about 16
	panelOpen = 170 * time.Millisecond
)

type tile struct{ x, y, w, h float64 }

// The order is also that of the keyboard.
var panelTiles = [...]tile{{14, 172, 320, 76}, {14, 256, 156, 56}, {178, 256, 156, 56}, {14, 320, 156, 56}, {178, 320, 156, 56}, {14, 388, 320, 50}}

const (
	tileVersions = iota
	tileSettings
	tilePause
	tileCopied
	tileConsole
	tileStop
)

// tileAt says which tile lies at a point of the window, its shadow included.
func tileAt(x, y float64) int {
	for i, t := range panelTiles {
		if roundRect(t.x, t.y, t.w, t.h, 14)(x-sheetMargin, y-sheetMargin) < 0 {
			return i
		}
	}
	return -1
}

type panel struct {
	hwnd     win.HWND
	state    func() panelState
	do       panelActions
	k        float64 // pixels per unit
	texts    texts
	open     bool
	opened   time.Time
	closed   time.Time
	x, y     int32         // resting place
	focus    int           // chosen with the keyboard, or -1
	people   [2][2]float64 // where their arrows are drawn, still on the way to where they are
	speed    [2]float64    // of the arrows, to the right
	last     time.Time     // when the map was drawn
	frame    *canvas
	bridge   float64 // how far it is there, from 0 to 1
	theme    theme
	still    *canvas // everything but the map
	stillKey string  // what it shows
}

func startPanel(state func() panelState, do panelActions) *panel {
	p := &panel{state: state, do: do, texts: texts{}, k: float64(win.SystemDPI()) / 96, focus: -1}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			switch m {
			case win.WM_APP:
				p.toggle(win.Point{X: int32(w), Y: int32(l)})
				return 0
			case win.WM_TIMER:
				p.draw()
				return 0
			case win.WM_ACTIVATE:
				if w&0xFFFF == 0 {
					p.hide()
				}
				return 0
			case win.WM_LBUTTONUP:
				p.press(tileAt(float64(int16(l))/p.k, float64(int16(l>>16))/p.k))
				return 0
			case win.WM_KEYDOWN:
				p.key(w)
				return 0
			}
			return win.DefProc(h, m, w, l)
		})
		win.Class("CrosSharePanel", proc)
		// layered, topmost, no taskbar button
		p.hwnd = win.Create(0x80000|0x8|0x80, "CrosSharePanel", "CrosShare", 0x80000000, 0, 0, 1, 1, 0)
		close(ready)
		win.Loop()
	}()
	<-ready
	return p
}

// show opens the panel near the given point, or closes it if it is open.
func (p *panel) show(near win.Point) { win.Post(p.hwnd, win.WM_APP, uintptr(near.X), uintptr(near.Y)) }

func (p *panel) toggle(near win.Point) {
	// The click on the icon has already taken the focus away and closed it.
	if p.open || time.Since(p.closed) < 300*time.Millisecond {
		p.hide()
		return
	}
	w, h, gap := int32(panelW*p.k), int32(panelH*p.k), int32(12*p.k)
	area := win.WorkArea(near)
	m := int32(sheetMargin * p.k)
	p.x = min(max(near.X-w/2, area.Left+gap), area.Right-w-gap) - m
	p.y = min(max(near.Y-h-gap, area.Top+gap), area.Bottom-h-gap) - m
	p.theme, p.still = themeNow(), nil
	p.open, p.opened, p.focus = true, time.Now(), -1
	p.people, p.speed, p.last = [2][2]float64{}, [2]float64{}, time.Time{}
	p.draw()
	win.Show(p.hwnd, 5)
	win.Front(p.hwnd)
	win.Timer(p.hwnd, panelTick)
}

func (p *panel) hide() {
	if !p.open {
		return
	}
	p.open, p.closed = false, time.Now()
	win.StopTimer(p.hwnd)
	win.Show(p.hwnd, 0)
}

func (p *panel) press(i int) {
	switch i {
	case tileVersions:
		p.hide()
		p.do.versions()
	case tileSettings:
		p.hide()
		p.do.settings()
	case tilePause: // stays open and shows the change
		go p.do.pause(!p.state().Paused)
	case tileCopied:
		p.hide()
		p.do.copied()
	case tileConsole:
		p.hide()
		p.do.console()
	case tileStop:
		p.hide()
		p.do.stop()
	}
}

func (p *panel) key(k uintptr) {
	n := len(panelTiles)
	switch k {
	case 0x1B:
		p.hide()
	case 0x28, 0x27, 0x09: // down, right, tab
		p.focus = (p.focus + 1) % n
	case 0x26, 0x25: // up, left
		p.focus = (max(p.focus, 0) + n - 1) % n
	case 0x0D, 0x20:
		p.press(p.focus)
	}
}

func (p *panel) draw() {
	if !p.open {
		return
	}
	at := win.CursorPos()
	hover := tileAt(float64(at.X-p.x)/p.k, float64(at.Y-p.y)/p.k)
	s := p.state()
	// It rises into its place.
	part := min(float64(time.Since(p.opened))/float64(panelOpen), 1)
	rise := (1 - part) * (1 - part)
	c := p.picture(s, hover, time.Since(p.opened).Seconds())
	win.SetPos(p.hwnd, ^win.HWND(0), p.x, p.y+int32(rise*26*p.k), 0, 0, 0x1|0x10)
	win.SetLayered(p.hwnd, int32(c.w), int32(c.h), c.faded(1-rise))
}

var (
	black = [3]byte{0x14, 0x14, 0x14}
	white = [3]byte{255, 255, 255}
)

// picture draws the panel. at is how long it has been open, in seconds.
func (p *panel) picture(s panelState, hover int, at float64) *canvas {
	if p.theme == (theme{}) {
		p.theme = lightTheme
	}
	if key := fmt.Sprint(hover, p.focus, s.Paused, s.Update, s.Version, s.Their); p.still == nil || p.stillKey != key {
		p.still, p.stillKey = p.drawTiles(s, hover), key
	}
	if p.frame == nil || p.frame.w != p.still.w {
		p.frame = newCanvas(p.still.w, p.still.h)
	}
	c := p.frame
	copy(c.px, p.still.px)
	p.drawMap(c, s, at)
	return c
}

func (p *panel) drawTiles(s panelState, hover int) *canvas {
	k, m, th := p.k, sheetMargin, p.theme
	c := newSheet(panelW, panelH, 24, k, th)
	for i, t := range panelTiles {
		x, y := m+t.x, m+t.y
		back, front, soft := th.card, th.ink, th.soft
		switch {
		case i == tileStop:
			back = th.ground
		case i == tileVersions && s.Update.State == "offer":
			back, front = s.Their, ink(s.Their)
			soft = mixColor(front, back, .75)
		case i == tilePause && s.Paused:
			back, front = th.ink, th.ground
		}
		if i == hover {
			back = mixColor(front, back, .07)
		}
		if i == p.focus {
			c.round((x-4)*k, (y-4)*k, (t.w+8)*k, (t.h+8)*k, 20*k, th.ink)
			c.round((x-2)*k, (y-2)*k, (t.w+4)*k, (t.h+4)*k, 18*k, th.ground)
		}
		c.round(x*k, y*k, t.w*k, t.h*k, 16*k, back)
		if i == tileVersions {
			number, title, line := s.Version, "Verzije", "Pogledaj šta je novo"
			if s.Update.State == "offer" {
				number, title, line = s.Update.Version, "Nova verzija", "Pogledaj i ažuriraj"
			} else if s.Update.State == "loading" {
				number, title, line = s.Update.Version, "Preuzimam", "Program će se sam pokrenuti"
			}
			w := c.text(p.texts, (x+18)*k, (y+7)*k, number, faceSign, 50*k, 140*k, 0, front)
			at := (x+18+16)*k + w
			c.text(p.texts, at, (y+17)*k, title, faceText, 16*k, (x+t.w-14)*k-at, 0, front)
			c.text(p.texts, at, (y+38)*k, line, faceBody, 14*k, (x+t.w-14)*k-at, 0, soft)
			continue
		}
		name := map[int]string{tileSettings: "Podešavanja", tilePause: "Pauza", tileCopied: "Kopirano", tileConsole: "Konzola", tileStop: "Zaustavi CrosShare"}[i]
		if i == tilePause && s.Paused {
			name = "Nastavi"
		}
		if i == tileStop {
			front = soft
		}
		c.text(p.texts, (x+t.w/2)*k, (y+t.h/2-11)*k, name, faceText, 15.5*k, (t.w-20)*k, .5, front)
	}
	return c
}

// drawMap shows the two monitors, with everybody where they are now. The names
// lie above the arrows and the state of the connection below the monitors, so
// nothing ever walks over anything else.
func (p *panel) drawMap(c *canvas, s panelState, at float64) {
	k, m, th := p.k, sheetMargin, p.theme
	const (
		side, gap, top, high = 14.0, 16.0, 14.0, 116.0
		wide                 = (panelW - 2*side - gap) / 2
		size                 = 2.1 // of the arrows
	)
	theirs := s.Their
	if !s.Connected {
		theirs = mixColor(s.Their, [3]byte{0xA3, 0xA8, 0xB1}, .12)
	}
	colors := [2][3]byte{s.My, theirs} // left, right
	mine := 0
	if !s.PeerRight {
		mine = 1
		colors[0], colors[1] = colors[1], colors[0]
	}
	wall := s.Paused || s.FarPaused

	now := time.Now()
	ease := 1 - math.Exp(-min(now.Sub(p.last).Seconds(), .1)*10)
	if p.last.IsZero() {
		ease = 1
	}
	p.last = now
	want := 0.0
	if s.Connected && !wall {
		want = 1
	}
	p.bridge += (want - p.bridge) * ease

	// All that follows is in pixels.
	x0, y0, mid := (m+side)*k, (m+top)*k, (m+panelW/2)*k
	left := roundRect(x0, y0, wide*k, high*k, 16*k)
	right := roundRect(mid+gap/2*k, y0, wide*k, high*k, 16*k)
	cy := y0 + 74*k
	half := 15 * k * p.bridge
	neck := roundRect(mid-gap*k, cy-half, 2*gap*k, 2*half, 0)
	soft := 9 * k // how gently the bridge grows out of the monitors
	for py := max(int(y0)-1, 0); py < min(int(y0+high*k)+2, c.h); py++ {
		fy := float64(py) + .5
		for px := max(int(x0)-1, 0); px < min(int(mid+(gap/2+wide)*k)+2, c.w); px++ {
			fx := float64(px) + .5
			col := colors[0]
			d := left(fx, fy)
			if fx > mid {
				col, d = colors[1], right(fx, fy)
			}
			if half > .5 && math.Abs(fx-mid) < 2*gap*k {
				d = joined(d, neck(fx, fy), soft)
			}
			if a := min(max(.5-d, 0), 1); a > 0 {
				c.dot(px, py, col, a)
			}
		}
	}
	if wall {
		c.round(mid-2*k, cy-24*k, 4*k, 48*k, 2*k, th.ink)
	}

	for who := 1; who >= 0; who-- {
		home, pos, away := mine, s.Me, s.Away
		if who == 1 {
			home, pos, away = 1-mine, s.Them, s.Present
			if !away {
				pos = [2]float64{.5, .5} // nobody tells us where they are at home
			}
		}
		on := home
		if away {
			on = 1 - home
		}
		from := x0
		if on == 1 {
			from = mid + gap/2*k
		}
		goal := [2]float64{from + (14+pos[0]*(wide-28-12.2*size))*k, y0 + (54+pos[1]*14)*k}
		q := &p.people[who]
		if q[0] == 0 {
			*q = goal
		}
		if (q[0] > mid) != (goal[0] > mid) { // over the bridge
			goal = [2]float64{mid + 20*k, cy - 14*k}
			if q[0] > mid {
				goal[0] = mid - 20*k
			}
		}
		for i := range q {
			q[i] += (goal[i] - q[i]) * ease
		}
		// At home an arrow is a darker shade of its ground. Away it looks as it
		// does on the real screen.
		col, edge := mixColor(ink(colors[home]), colors[home], .86), 0.0
		if b2i(q[0]+4*k > mid) != home {
			col, edge = colors[home], 1.8*k
		}
		c.arrow(q[0], q[1], size*k, edge, col)
	}

	names := [2]string{s.Name, "Nema ga"}
	if s.Connected {
		names[1] = "Gost"
		if s.Guest != "" {
			names[1] = s.Guest
		}
	}
	for who, name := range names {
		on := mine
		if who == 1 {
			on = 1 - mine
		}
		x := x0 + 14*k
		if on == 1 {
			x = mid + (gap/2+14)*k
		}
		c.text(p.texts, x, y0+9*k, name, faceSign, 27*k, (wide-28)*k, 0, ink(colors[on]))
	}

	status, dot := "Čekam drugi računar", th.soft
	switch {
	case s.Odd:
		status = "Različite verzije"
	case s.Paused:
		status = "Pauza"
	case s.FarPaused:
		status = "Gost je uključio pauzu"
	case s.Connected:
		status, dot = "Povezano", [3]byte{0x1F, 0xB8, 0x6A}
		if s.Delay > 0 {
			status += ", " + strings.Replace(fmt.Sprint(s.Delay), ".", ",", 1) + " ms"
		}
	}
	w := float64(p.texts.get(status, faceText, int(14*k+.5)).w)
	c.round(mid-w/2-13*k, (m+top+high+18.5)*k, 8*k, 8*k, 4*k, dot)
	c.text(p.texts, mid+5*k, (m+top+high+12)*k, status, faceText, 14*k, 290*k, .5, th.soft)
}

// joined puts two shapes together as if they were drops of water. soft is how
// wide the place is where one becomes the other.
func joined(a, b, soft float64) float64 {
	h := max(soft-math.Abs(a-b), 0) / soft
	return min(a, b) - h*h*soft/4
}

func b2i(on bool) int {
	if on {
		return 1
	}
	return 0
}

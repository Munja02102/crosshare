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
// draws it itself, so it is there at once. Its upper part is the same map of
// the two monitors as in the settings window, alive while the panel is open.

type panelState struct {
	live
	Name      string // mine
	Version   string // mine
	My, Their [3]byte
	PeerRight bool
}

type panelActions struct {
	versions, settings, console, stop func()
	pause                             func(on bool)
}

const (
	panelW    = 360.0 // in units of 1/96 inch, like all sizes here
	panelH    = 440.0
	panelMap  = 188.0
	panelTick = 10 // milliseconds between pictures; Windows makes it about 16
	panelOpen = 170 * time.Millisecond
)

type tile struct{ x, y, w, h float64 }

// The order is also that of the keyboard.
var panelTiles = [...]tile{{16, 204, 328, 92}, {16, 308, 158, 64}, {186, 308, 158, 64}, {16, 386, 158, 40}, {186, 386, 158, 40}}

const (
	tileVersions = iota
	tileSettings
	tilePause
	tileConsole
	tileStop
)

func tileAt(x, y float64) int {
	for i, t := range panelTiles {
		if roundRect(t.x, t.y, t.w, t.h, 14)(x, y) < 0 {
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
	p.x = min(max(near.X-w/2, area.Left+gap), area.Right-w-gap)
	p.y = min(max(near.Y-h-gap, area.Top+gap), area.Bottom-h-gap)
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
	if part < 1 {
		for i, v := range c.px {
			c.px[i] = byte(float64(v) * (1 - rise))
		}
	}
	win.SetPos(p.hwnd, ^win.HWND(0), p.x, p.y+int32(rise*26*p.k), 0, 0, 0x1|0x10)
	win.SetLayered(p.hwnd, int32(c.w), int32(c.h), c.px)
}

var (
	black = [3]byte{0x14, 0x14, 0x14}
	white = [3]byte{255, 255, 255}
	grey  = [3]byte{0x2B, 0x2B, 0x2B}
	light = [3]byte{0x3D, 0x3D, 0x3D}
)

// picture draws the panel. at is how long it has been open, in seconds.
func (p *panel) picture(s panelState, hover int, at float64) *canvas {
	k := p.k
	if p.frame == nil {
		p.frame = newCanvas(int(panelW*k), int(panelH*k))
	}
	c := p.frame
	if key := fmt.Sprint(hover, p.focus, s.Paused, s.Update, s.Version, s.Their); p.still == nil || p.stillKey != key {
		p.still, p.stillKey = p.drawTiles(s, hover), key
	}
	copy(c.px, p.still.px)
	p.drawMap(c, s, at)
	return c
}

func (p *panel) drawTiles(s panelState, hover int) *canvas {
	k := p.k
	c := newCanvas(int(panelW*k), int(panelH*k))
	c.round(0, 0, panelW*k, panelH*k, 24*k, black)
	for i, t := range panelTiles {
		back, front := grey, white
		if i >= tileConsole {
			back = black
		}
		switch {
		case i == tileVersions && s.Update.State == "offer":
			back, front = s.Their, ink(s.Their)
		case i == tilePause && s.Paused:
			back, front = white, black
		}
		if i == hover {
			back = mixColor(back, front, .86)
		}
		if i == p.focus {
			c.round((t.x-4)*k, (t.y-4)*k, (t.w+8)*k, (t.h+8)*k, 20*k, white)
			c.round((t.x-2)*k, (t.y-2)*k, (t.w+4)*k, (t.h+4)*k, 18*k, black)
		}
		c.round(t.x*k, t.y*k, t.w*k, t.h*k, 16*k, back)
		middle := func(text string) {
			c.text(p.texts, (t.x+t.w/2)*k, (t.y+t.h/2-13)*k, text, faceText, 17*k, (t.w-20)*k, .5, front)
		}
		switch i {
		case tileVersions:
			number, title, line := s.Version, "Verzije", "Pogledaj šta je novo"
			if s.Update.State == "offer" {
				number, title, line = s.Update.Version, "Nova verzija", "Pogledaj i ažuriraj"
			} else if s.Update.State == "loading" {
				number, title, line = s.Update.Version, "Preuzimam", "Program će se sam pokrenuti"
			}
			w := c.text(p.texts, (t.x+18)*k, (t.y+8)*k, number, faceSign, 62*k, 150*k, 0, front)
			x := (t.x+18+18)*k + w
			c.text(p.texts, x, (t.y+18)*k, title, faceSign, 25*k, (t.x+t.w-14)*k-x, 0, front)
			c.text(p.texts, x, (t.y+50)*k, line, faceText, 14.5*k, (t.x+t.w-14)*k-x, 0, front)
		case tileSettings:
			middle("Podešavanja")
		case tilePause:
			if s.Paused {
				middle("Nastavi")
			} else {
				middle("Pauza")
			}
		case tileConsole:
			middle("Konzola")
		case tileStop:
			middle("Zaustavi")
		}
	}
	return c
}

// drawMap shows the two monitors, with everybody where they are now. The names
// lie above the arrows and the state of the connection below them, so nothing
// ever walks over anything else.
func (p *panel) drawMap(c *canvas, s panelState, at float64) {
	k := p.k
	w, h, mid := panelW*k, panelMap*k, panelW*k/2
	theirs := s.Their
	if !s.Connected {
		theirs = mixColor(s.Their, [3]byte{0x9A, 0x9D, 0xA3}, .16)
	}
	colors := [2][3]byte{s.My, theirs} // left, right
	mine := 0
	if !s.PeerRight {
		mine = 1
		colors[0], colors[1] = colors[1], colors[0]
	}
	wall := s.Paused || s.FarPaused

	now := time.Now()
	ease := 1 - math.Exp(-min(now.Sub(p.last).Seconds(), .1)*9)
	p.last = now
	const size = 2.7 // of the arrows
	var half [2]int  // on which monitor everybody is
	for who := range 2 {
		home, pos, away := mine, s.Me, s.Away
		if who == 1 {
			home, pos, away = 1-mine, s.Them, s.Present
			if !away {
				pos = [2]float64{.5, .5} // nobody tells us where they are at home
			}
		}
		half[who] = home
		if away {
			half[who] = 1 - home
		}
		goal := [2]float64{(float64(half[who])*panelW/2 + 22 + pos[0]*(panelW/2-44-12.2*size)) * k, (60 + pos[1]*32) * k}
		q := &p.people[who]
		if q[0] == 0 {
			*q = goal
		}
		p.speed[who] = (goal[0] - q[0]) * ease
		for i := range q {
			q[i] += (goal[i] - q[i]) * ease
		}
	}

	// The edge between them gives way where somebody goes through.
	line := 2.0 * k
	if wall {
		line = 9 * k
	}
	for y := range int(h) {
		fy := float64(y) + .5
		seam := mid
		if !wall {
			seam += 2.5 * k * math.Sin(fy/(21*k)+at*2.1) * math.Sin(math.Pi*fy/h)
			for who, q := range p.people {
				dx, dy := (q[0]+5*k-mid)/(40*k), (fy-q[1]-24*k)/(26*k)
				seam += min(max(p.speed[who]*3, -16*k), 16*k) * math.Exp(-dx*dx-dy*dy)
			}
		}
		row, below := c.px[y*c.w*4:(y+1)*c.w*4], p.still.px[y*c.w*4:]
		for x := range min(int(w), c.w) {
			d := float64(x) + .5 - seam
			col := colors[0]
			if d > 0 {
				col = colors[1]
			}
			if near := math.Abs(d) - line; near < .5 {
				col = mixColor(col, black, min(near+.5, 1)*b2f(near > -.5))
			}
			a := int(below[x*4+3]) // the round corners
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = byte(int(col[2])*a/255), byte(int(col[1])*a/255), byte(int(col[0])*a/255), byte(a)
		}
	}

	// At home an arrow is a darker shade of its ground. Away it looks as it does
	// on the real screen.
	for who := 1; who >= 0; who-- {
		home := mine
		if who == 1 {
			home = 1 - mine
		}
		q, col, edge := p.people[who], mixColor(ink(colors[home]), colors[home], .8), 0.0
		if on := b2i(q[0]+5*k > mid); on != home {
			col, edge = colors[home], 2*k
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
		side := mine
		if who == 1 {
			side = 1 - mine
		}
		x := 20.0
		if side == 1 {
			x = panelW/2 + 18
		}
		c.text(p.texts, x*k, 12*k, name, faceSign, 36*k, (panelW/2-36)*k, 0, ink(colors[side]))
	}

	status := "Čekam drugi računar"
	switch {
	case s.Odd:
		status = "Različite verzije"
	case s.Paused:
		status = "Pauza"
	case s.FarPaused:
		status = "Gost je uključio pauzu"
	case s.Connected && s.Delay > 0:
		status = "Povezano, " + strings.Replace(fmt.Sprint(s.Delay), ".", ",", 1) + " ms"
	case s.Connected:
		status = "Povezano"
	}
	m := p.texts.get(status, faceText, int(14*k+.5))
	pw := float64(m.w) + 28*k
	c.round(mid-pw/2, h-32*k, pw, 32*k, 14*k, black)
	c.round(mid-pw/2, h-14*k, pw, 14*k, 0, black)
	c.text(p.texts, mid, h-26*k, status, faceText, 14*k, 300*k, .5, white)
}

func b2i(on bool) int {
	if on {
		return 1
	}
	return 0
}

func b2f(on bool) float64 { return float64(b2i(on)) }

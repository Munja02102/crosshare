package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"crosshare/internal/win"
)

func TestLookHereIsHeld(t *testing.T) {
	a := newArbiter(true)
	var told []bool
	a.point = func(on bool) { told = append(told, on) }
	key := func(vk uint16, down bool) bool { return a.physicalKey(event{vk: vk, down: down}) }
	if key('A', true) || key('A', false) {
		t.Error("an ordinary A was taken")
	}
	key(0xA2, true)
	if key('A', true) || key('A', false) {
		t.Error("Ctrl+A was taken")
	}
	key(0xA4, true)
	if !key('A', true) || !a.view().see[local] {
		t.Fatal("Ctrl+Alt+A does nothing")
	}
	key('A', true) // it repeats
	key(0xA2, false)
	if a.view().see[local] {
		t.Error("the circles go on without Ctrl")
	}
	if !key('A', true) || !key('A', false) {
		t.Error("the letter would be typed after Ctrl is let go")
	}
	if len(told) != 2 || !told[0] || told[1] {
		t.Errorf("the other side was told %v", told)
	}
	key(0xA4, false)
	if key('A', true) {
		t.Error("an ordinary A is taken afterwards")
	}
}

func TestLookHereIsShownWhereTheMouseIs(t *testing.T) {
	a := newArbiter(true)
	a.see[local] = look1{on: true, at: time.Now()}
	a.away = true
	if a.view().see[local] {
		t.Error("circles on a screen the mouse has left")
	}
	a.remoteSee(true)
	if a.view().see[remote] {
		t.Error("circles for a guest who is not here")
	}
	a.present = true
	if !a.view().see[remote] {
		t.Error("no circles for the guest")
	}
	a.see[remote].at = time.Now().Add(-time.Minute)
	if a.view().see[remote] {
		t.Error("the circles never end")
	}
	a.remoteSee(true)
	a.setConnected(false)
	if a.see[remote].on {
		t.Error("the circles outlive the connection")
	}
}

// The circles come and go on the real screen, near its corner, and leave no
// timer behind.
func TestCirclesOnTheScreen(t *testing.T) {
	a := newArbiter(true)
	n := &node{arb: a}
	at := win.Point{X: 230, Y: 230}
	a.mu.Lock()
	a.present, a.p[remote].pos = true, at
	a.mu.Unlock()
	o := startOverlay(a, [3]byte{255, 90, 31}, [3]byte{47, 155, 255})
	a.redraw = o.redraw
	ring := func() (h win.HWND) {
		for _, w := range win.Windows() {
			if r := win.WindowRect(w); r.Right-r.Left == int32(2*circleReach*win.SystemDPI()/96) && r.Right-r.Left == r.Bottom-r.Top && win.RootAt(at) != w {
				h = w
			}
		}
		return h
	}
	n.frame(frame{msgSee, []byte{1}})
	if !eventually(time.Second, func() bool { return ring() != 0 }) {
		t.Fatal("no circles")
	}
	time.Sleep(700 * time.Millisecond)
	r := win.WindowRect(ring())
	if m := (win.Point{X: (r.Left + r.Right) / 2, Y: (r.Top + r.Bottom) / 2}); m != at {
		t.Errorf("the circles are around %v, the mouse is at %v", m, at)
	}
	if dir := os.Getenv("CROSSHARE_PICTURE"); dir != "" {
		savePicture(t, filepath.Join(dir, "krugovi-ekran.png"), &canvas{int(r.Right - r.Left), int(r.Bottom - r.Top), win.Grab(r)})
	}
	n.frame(frame{msgSee, []byte{0}})
	if !eventually(time.Second, func() bool { return ring() == 0 }) {
		t.Error("the circles stay")
	}
	a.mu.Lock()
	a.present = false
	a.mu.Unlock()
	o.redraw()
}

// TestCirclesPicture draws them. With CROSSHARE_PICTURE it saves the picture.
func TestCirclesPicture(t *testing.T) {
	c := newCircles(0)
	c.measure(2 * circleReach)
	c.color = [3]byte{255, 90, 31}
	start := time.Now()
	for i := range 60 {
		c.draw(time.Duration(i)*16*time.Millisecond, 1)
	}
	t.Logf("one picture takes %v", time.Since(start)/60)
	c.draw(1500*time.Millisecond, 1)
	seen := 0
	for i := 3; i < len(c.px); i += 4 {
		if c.px[i] > 0 {
			seen++
		}
		if c.px[i-1] > c.px[i] || c.px[i-2] > c.px[i] || c.px[i-3] > c.px[i] {
			t.Fatal("a colour is stronger than its opacity")
		}
	}
	if part := float64(seen) / float64(len(c.far)); part < .05 || part > .5 {
		t.Errorf("%.2f of the picture is covered", part)
	}
	if dir := os.Getenv("CROSSHARE_PICTURE"); dir != "" {
		b := newCanvas(c.size, c.size)
		for i := 0; i < len(b.px); i += 4 {
			g := 235
			if i/4%c.size > c.size/2 {
				g = 25
			}
			rest := 255 - int(c.px[i+3])
			for j := range 3 {
				b.px[i+j] = byte(int(c.px[i+j]) + g*rest/255)
			}
			b.px[i+3] = 255
		}
		savePicture(t, filepath.Join(dir, "krugovi.png"), b)
	}
}

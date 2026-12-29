package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crosshare/internal/win"
)

// dib makes a copied picture whose upper half is red and lower half blue.
func dib(w, h, bits int, topFirst bool) []byte {
	b := make([]byte, 40)
	line := (w*bits/8 + 3) &^ 3
	binary.LittleEndian.PutUint32(b, 40)
	binary.LittleEndian.PutUint32(b[4:], uint32(w))
	binary.LittleEndian.PutUint32(b[8:], uint32(h))
	if topFirst {
		binary.LittleEndian.PutUint32(b[8:], uint32(-int32(h)))
	}
	binary.LittleEndian.PutUint16(b[14:], uint16(bits))
	px := make([]byte, line*h)
	for y := range h {
		row := y
		if !topFirst {
			row = h - 1 - y
		}
		for x := range w {
			if y < h/2 {
				px[row*line+x*bits/8+2] = 255
			} else {
				px[row*line+x*bits/8] = 255
			}
		}
	}
	return append(b, px...)
}

func TestThumbnails(t *testing.T) {
	for _, bits := range []int{24, 32} {
		for _, first := range []bool{true, false} {
			c := thumbnail(dib(301, 200, bits, first), 60, 34)
			if c == nil {
				t.Fatal("no picture", bits)
			}
			up, down := c.px[(4*60+30)*4:], c.px[(30*60+30)*4:]
			if up[2] != 255 || up[0] != 0 || down[0] != 255 || down[2] != 0 || up[3] != 255 {
				t.Errorf("%d bits, %v: %v and %v", bits, first, up[:4], down[:4])
			}
		}
	}
	whole := dib(50, 50, 32, false)
	for n := range 200 { // nothing that comes from elsewhere may make it fail
		thumbnail(whole[:len(whole)-1-n*50], 60, 34)
		broken := append([]byte(nil), whole...)
		broken[n%40] ^= 0xFF
		thumbnail(broken, 60, 34)
	}
}

func exampleHistory() *history {
	h := &history{on: true}
	h.add([]clipPart{{partPicture, dib(1920, 1080, 24, false)}}, false)
	for i, s := range []string{"https://www.rts.rs/vesti", "Milica, stižem u pet. Ponesi ključeve od podruma i onu crvenu fasciklu.", "Bulevar kralja Aleksandra 73", "060/123-4567"} {
		h.add(text(s), i%2 == 0)
	}
	return h
}

// TestSheetPictures draws everything in the new style and, with
// CROSSHARE_PICTURE set to a folder, saves the pictures.
func TestSheetPictures(t *testing.T) {
	dir := os.Getenv("CROSSHARE_PICTURE")
	for name, th := range map[string]theme{"svetlo": lightTheme, "tamno": darkTheme} {
		l := &copiedList{k: 1, texts: texts{}, all: exampleHistory().all(), chosen: 1, small: map[uint32]*canvas{},
			guest: func() (string, [3]byte, [3]byte) {
				return "Milica", [3]byte{0x2f, 0x9b, 0xff}, [3]byte{0xff, 0x5a, 0x1f}
			}}
		p := &panel{k: 1, texts: texts{}, focus: -1, theme: th}
		state := panelExample()
		state.Update = updateState{State: "offer", Version: "3.0"}
		pics := map[string]*canvas{"spisak": l.picture(th), "poruka": toastPicture(texts{}, "Stranica je otvorena kod drugog", 1, th), "panel": p.picture(state, tileCopied, .7)}
		l.all = nil
		pics["prazan"] = l.picture(th)
		for what, c := range pics {
			for i := 0; i < len(c.px); i += 4 {
				if a := c.px[i+3]; c.px[i] > a || c.px[i+1] > a || c.px[i+2] > a {
					t.Fatalf("%s: a colour is stronger than its opacity", what)
				}
			}
			if c.px[3] != 0 || c.px[(c.h/2*c.w+c.w/2)*4+3] != 255 {
				t.Errorf("%s: the edge should be clear and the middle solid", what)
			}
			if dir != "" {
				g := byte(225)
				if th == darkTheme {
					g = 60
				}
				b := newCanvas(c.w, c.h)
				b.round(-9, -9, float64(c.w+18), float64(c.h+18), 0, [3]byte{g, g, g})
				for i := 0; i < len(b.px); i += 4 {
					for j := range 3 {
						b.px[i+j] = byte(int(c.px[i+j]) + int(g)*(255-int(c.px[i+3]))/255)
					}
				}
				savePicture(t, filepath.Join(dir, "s-"+what+"-"+name+".png"), b)
			}
		}
	}
}

// The list opens in a corner of the real screen for a moment. Neither the mouse
// nor the focus changes.
func TestCopiedListIsUsedWithoutFocus(t *testing.T) {
	a := newArbiter(true)
	a.present = true
	a.p[remote].pos = win.Point{X: 60, Y: 60}
	h := exampleHistory()
	picked := make(chan uint32, 3)
	l := startCopiedList(a, h, func(u user, id uint32) {
		if u != remote {
			t.Error("picked for the wrong person")
		}
		picked <- id
	}, func() (string, [3]byte, [3]byte) { return "Milica", [3]byte{1, 2, 3}, [3]byte{4, 5, 6} })
	before := win.Foreground()
	press := func(vk uint16) {
		a.remoteInput(event{kind: evKey, vk: vk, down: true})
		a.remoteInput(event{kind: evKey, vk: vk})
	}
	opened := func() bool { return l.open.Load() && win.IsVisible(l.hwnd) }
	closed := func() bool { return !l.open.Load() && !win.IsVisible(l.hwnd) }

	l.toggle(remote)
	if !eventually(2*time.Second, opened) {
		t.Fatal("it did not open")
	}
	if win.Foreground() != before {
		t.Error("it took the focus")
	}
	press('2')
	if id := <-picked; id != h.all()[1].id {
		t.Error("2 gave", id)
	}
	if !eventually(time.Second, closed) {
		t.Error("it stays open after a choice")
	}

	l.toggle(remote)
	eventually(2*time.Second, opened)
	press(0x28)
	press(0x28)
	press(0x0D)
	if id := <-picked; id != h.all()[2].id {
		t.Error("two steps down gave", id)
	}
	eventually(time.Second, closed)

	l.toggle(remote)
	eventually(2*time.Second, opened)
	a.remoteInput(event{kind: evMove, dx: 900, dy: 700})
	a.remoteInput(event{kind: evButton, down: true})
	if !eventually(time.Second, closed) {
		t.Error("a click elsewhere should close it")
	}

	l.toggle(remote)
	eventually(2*time.Second, opened)
	press(0x2E)
	press(0x1B)
	if !eventually(time.Second, closed) || len(h.all()) != 4 {
		t.Error("Delete, then Esc", len(h.all()))
	}
	if a.captor != nil || len(picked) != 0 {
		t.Error("something is left over")
	}
	for _, e := range a.p[remote].queue {
		if e.kind == evKey {
			t.Errorf("the window below got key %x", e.vk)
		}
	}
}

func TestToastComesAndGoes(t *testing.T) {
	n := startToast()
	n.show("Proba")
	if !eventually(time.Second, func() bool { return win.IsVisible(n.hwnd) }) {
		t.Fatal("not shown")
	}
	if !eventually(toastLasts+time.Second, func() bool { return !win.IsVisible(n.hwnd) }) {
		t.Error("it stays")
	}
}

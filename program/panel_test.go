package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func panelExample() panelState {
	return panelState{
		live: live{Connected: true, Delay: 1.8, Guest: "Milica", Me: [2]float64{.4, .5}, Them: [2]float64{.6, .4}, Present: true},
		Name: "Ana", Version: "1.5", My: [3]byte{0x2f, 0x9b, 0xff}, Their: [3]byte{0xff, 0x5a, 0x1f}, PeerRight: true,
	}
}

// TestPanelPicture draws the panel in all its moods and, with
// CROSSHARE_PICTURE set to a folder, saves the pictures.
func TestPanelPicture(t *testing.T) {
	offer := panelExample()
	offer.Update = updateState{State: "offer", Version: "1.6"}
	paused := panelExample()
	paused.Paused, paused.Present, paused.PeerRight = true, false, false
	alone := panelExample()
	alone.live, alone.Name = live{}, "Najduže ime na svetu ikad"
	bright := panelExample()
	bright.My, bright.Their, bright.Version = [3]byte{0xff, 0xd2, 0x3f}, [3]byte{0x5b, 0x2b, 0xd9}, "28.12.2026. 10:44"
	for name, s := range map[string]panelState{"obican": panelExample(), "nova": offer, "pauza": paused, "sam": alone, "boje": bright} {
		for _, k := range []float64{1, 1.5} {
			p := &panel{k: k, texts: texts{}, focus: -1}
			if name == "obican" {
				p.focus = tileSettings
			}
			start := time.Now()
			c := p.picture(s, tileConsole, .7)
			first := time.Since(start)
			for i := 0; i < len(c.px); i += 4 {
				if a := c.px[i+3]; c.px[i] > a || c.px[i+1] > a || c.px[i+2] > a {
					t.Fatalf("%s: a colour is stronger than its alpha at %d", name, i/4)
				}
			}
			if c.px[3] != 0 || c.px[(c.h/2*c.w+c.w/2)*4+3] != 255 {
				t.Errorf("%s: the corners should be round and the middle solid", name)
			}
			start = time.Now()
			p.picture(s, -1, .8)
			t.Logf("%s x%.1f: first %v, then %v", name, k, first.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
			if dir := os.Getenv("CROSSHARE_PICTURE"); dir != "" && k == 1 {
				m := image.NewNRGBA(image.Rect(0, 0, c.w, c.h))
				for i := 0; i < len(c.px); i += 4 {
					a := int(c.px[i+3])
					for j := range 3 {
						m.Pix[i+j] = byte(int(c.px[i+2-j]) + 200*(255-a)/255)
					}
					m.Pix[i+3] = 255
				}
				f, _ := os.Create(filepath.Join(dir, "panel-"+name+".png"))
				png.Encode(f, m)
				f.Close()
			}
		}
	}
}

func TestPanelTiles(t *testing.T) {
	for i, r := range panelTiles {
		if got := tileAt(sheetMargin+r.x+r.w/2, sheetMargin+r.y+r.h/2); got != i {
			t.Errorf("the middle of tile %d belongs to %d", i, got)
		}
	}
	if tileAt(5, 5) != -1 || tileAt(sheetMargin+174, sheetMargin+280) != -1 {
		t.Error("the gaps should do nothing")
	}
	var did []string
	did2 := func(s string) func() { return func() { did = append(did, s) } }
	paused := make(chan bool, 1)
	p := &panel{state: panelExample, focus: -1, do: panelActions{versions: did2("versions"), settings: did2("settings"), copied: did2("copied"), console: did2("console"), stop: did2("stop"), pause: func(on bool) { paused <- on }}}
	p.key(0x28)
	p.key(0x0D) // the first one
	p.key(0x26)
	p.key(0x0D) // round to the last one
	p.press(-1)
	if len(did) != 2 || did[0] != "versions" || did[1] != "stop" {
		t.Errorf("did %q", did)
	}
	if p.press(tilePause); !<-paused {
		t.Error("the pause was not switched on")
	}
}

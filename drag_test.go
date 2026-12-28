package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"crosshare/internal/win"
)

// dragPair joins the transfers of two computers; the second one reads files in
// parts, as the helper does for Explorer.
func dragPair(t *testing.T) (from *transfers, offers chan []byte, reads *partReader) {
	reads = &partReader{}
	offers = make(chan []byte, 1)
	from = newTransfers(t.TempDir(), func(fs ...frame) error {
		for _, f := range fs {
			switch f.typ {
			case msgOffer:
				offers <- f.body
			case msgChunk:
				reads.arrived(bytes.Clone(f.body))
			}
		}
		return nil
	})
	reads.ask = func(b []byte) { go from.serveRead(b) }
	return from, offers, reads
}

func TestDraggedFilesAreReadInParts(t *testing.T) {
	from, offers, reads := dragPair(t)
	src := t.TempDir()
	big := make([]byte, 7*partSize+12345)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range big {
		big[i] = byte(r.Uint32())
	}
	os.MkdirAll(filepath.Join(src, "Šuma", "prazno"), 0o700)
	os.WriteFile(filepath.Join(src, "Šuma", "a.bin"), big, 0o600)
	os.WriteFile(filepath.Join(src, "nula"), nil, 0o600)
	id := from.newID()
	from.announceDrag(id, []string{filepath.Join(src, "Šuma"), filepath.Join(src, "nula")})
	to := newTransfers(t.TempDir(), nil)
	d, err := to.offered(<-offers)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, it := range d.Tree {
		names = append(names, it.Path)
	}
	if !d.Drag || d.ID != id || !slices.Equal(names, []string{"Šuma", "Šuma/a.bin", "Šuma/prazno", "nula"}) || d.Files != 2 || d.Bytes != int64(len(big)) {
		t.Fatalf("offer is %+v", d.offer)
	}
	f := reads.open(d.ID, 1, d.Tree[1].Size)
	if got, err := io.ReadAll(f); err != nil || !bytes.Equal(got, big) {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}
	// Some programs jump around.
	for range 20 {
		at := r.Int64N(int64(len(big)))
		f.Seek(at, io.SeekStart)
		b := make([]byte, min(len(big)-int(at), 1000))
		if _, err := io.ReadFull(f, b); err != nil || !bytes.Equal(b, big[at:int(at)+len(b)]) {
			t.Fatal("wrong bytes at", at, err)
		}
	}
	if n, err := reads.open(d.ID, 3, 0).Read(make([]byte, 5)); n != 0 || err != io.EOF {
		t.Error("the empty file", n, err)
	}
	for _, bad := range [][2]uint32{{d.ID, 99}, {d.ID + 5, 0}, {d.ID, 0}} {
		if _, err := reads.open(bad[0], bad[1], 10).Read(make([]byte, 5)); err == nil {
			t.Error("something that was not offered was sent:", bad)
		}
	}
	reads.ask = func([]byte) { go reads.fail() }
	if _, err := reads.open(d.ID, 1, 10).Read(make([]byte, 5)); err == nil {
		t.Error("a lost connection was not noticed")
	}
}

func TestDragPathsCannotEscape(t *testing.T) {
	to := newTransfers(t.TempDir(), nil)
	for _, p := range []string{"../x", "/x", "C:/x", "a/../../x", "a:b", ""} {
		b, _ := json.Marshal(offer{ID: 1, Names: []string{"a"}, Drag: true, Tree: []treeItem{{Path: p}}})
		if _, err := to.offered(b); err == nil {
			t.Errorf("path %q was accepted", p)
		}
	}
}

// The helper starts with the rights of Explorer, answers, and ends by itself.
func TestDragHelperAnswers(t *testing.T) {
	d := startDragger(func([]string) {}, func([]byte) {}, func() {})
	defer d.close()
	if !d.wait(dragHello, 5*time.Second) {
		t.Fatal("the helper did not start")
	}
	if !d.take() {
		t.Error("no answer to take")
	}
	if !d.ask(dragCancel, nil, dragStopped) {
		t.Error("no answer to cancel")
	}
	b, _ := json.Marshal(grabOrder{X: -5000, Y: -5000, Files: []string{`C:\x`}})
	if !d.ask(dragGrab, b, dragReady) {
		t.Error("no answer to grab")
	}
	// Without a press of the button the order can be taken back.
	d.forget(dragDone)
	if !d.ask(dragCancel, nil, dragStopped) || !d.wait(dragDone, time.Second) {
		t.Error("the order was not cancelled")
	}
}

func carrying(t *testing.T) (a *arbiter, dragged *[]win.Point) {
	a = &arbiter{wake: make(chan struct{}, 1), peerRight: true, edgePush: 50}
	for i := range a.p {
		a.p[i].held, a.p[i].live = map[uint16]event{}, map[uint16]event{}
	}
	a.redraw, a.unhand, a.leave = func() {}, func() {}, func(float64) {}
	a.present = true
	a.p[remote].pos = win.Point{X: 300, Y: 300}
	a.remoteCarries(7)
	return a, new([]win.Point)
}

func TestFilesDroppedBeforeTheyArrive(t *testing.T) {
	a, _ := carrying(t)
	a.remoteInput(event{kind: evButton}) // let go at once
	a.remoteInput(event{kind: evMove, dx: 100})
	if a.carryReady(8, nil) {
		t.Error("other files were taken")
	}
	if !a.carryReady(7, func(win.Point, func()) bool { return true }) || a.carryReady(7, nil) {
		t.Error("the files should be taken once")
	}
	var kinds []evKind
	for _, e := range a.p[remote].queue {
		kinds = append(kinds, e.kind)
		if e.kind != evMove && e.pt != (win.Point{X: 300, Y: 300}) {
			t.Errorf("%v happens at %v", e.kind, e.pt)
		}
	}
	if !slices.Equal(kinds, []evKind{evMove, evGrab, evButton}) {
		t.Errorf("queue is %v", kinds)
	}
}

func TestCarriedFilesCanBeGivenUp(t *testing.T) {
	a, _ := carrying(t)
	if v := a.view(); v.carrying == "" {
		t.Error("nothing is shown")
	}
	a.mu.Lock()
	a.dropRemote() // went home before the files were ready
	a.mu.Unlock()
	if a.carryReady(7, nil) {
		t.Error("the files came without the person")
	}
	a, _ = carrying(t)
	a.carryLost(7)
	if a.carries(7) || a.view().carrying != "" {
		t.Error("lost files are still carried")
	}
}

func TestDescribeFiles(t *testing.T) {
	for want, v := range map[string][2]int64{"1 fajl, 1 KB": {1, 5}, "3 fajla, 12 MB": {3, 12_400_000}, "12 fajlova, 1,5 GB": {12, 1_500_000_000}, "21 fajl, 2 MB": {21, 2e6}, "0 fajlova, 0 KB": {0, 0}} {
		if got := describeFiles(int(v[0]), v[1]); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}

// TestLabelPicture checks the label and, with CROSSHARE_PICTURE, saves a picture.
func TestLabelPicture(t *testing.T) {
	var sheet *image.NRGBA
	y := 10
	for _, c := range []struct {
		size int
		text string
		back [3]byte
	}{{40, "Teodor", [3]byte{255, 90, 31}}, {40, "3 fajla, 12 MB", [3]byte{255, 255, 255}}, {90, "Đurđa", [3]byte{47, 155, 255}}, {20, "žćčšđ", [3]byte{200, 224, 42}}} {
		w, h, b := withTag(arrow(c.back, c.size), c.size, c.text, c.back, ink(c.back), [3]byte{255, 255, 255})
		if w <= c.size || h < c.size || len(b) != w*h*4 {
			t.Fatalf("%q is %d x %d with %d bytes", c.text, w, h, len(b))
		}
		if sheet == nil {
			sheet = image.NewNRGBA(image.Rect(0, 0, 260, 330))
			for i := range sheet.Pix {
				sheet.Pix[i] = 255
				if i%4 != 3 {
					sheet.Pix[i] = 120
				}
			}
		}
		for i := 0; i < w*h; i++ {
			p, q := b[i*4:], sheet.PixOffset(10+i%w, y+i/w)
			for j := range 3 {
				if p[2-j] > p[3] {
					t.Fatal("a colour is stronger than its alpha")
				}
				sheet.Pix[q+j] = byte(int(p[2-j]) + 120*(255-int(p[3]))/255)
			}
		}
		y += h + 10
	}
	if p := os.Getenv("CROSSHARE_PICTURE"); p != "" {
		sheet.Set(0, 0, color.White)
		f, _ := os.Create(p)
		png.Encode(f, sheet)
		f.Close()
	}
}

package main

import (
	"context"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"crosshare/internal/win"
)

// These tests show a window of their own in another one, with real helpers and
// a real connection. Both windows stay behind all the others, and the mouse is
// not touched.

// movingWindow changes its picture whenever tick is called.
func movingWindow(t *testing.T, title string, r win.Rect) (h win.HWND, tick func()) {
	t.Helper()
	ready := make(chan win.HWND)
	var n atomic.Int32
	go func() {
		runtime.LockOSThread()
		win.Class("CrosShareMoving"+title, syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			if m == win.WM_PAINT {
				c := newCanvas(400, 200)
				v := byte(n.Load() * 9)
				c.round(0, 0, 400, 200, 0, [3]byte{v, 255 - v, 90})
				win.Paint(win.HWND(h), 400, 200, c.px, [3]byte{250, 250, 250})
				return 0
			}
			return win.DefProc(h, m, w, l)
		}))
		h := win.Create(0, "CrosShareMoving"+title, title, 0x00CF0000, r.Left, r.Top, r.Right-r.Left, r.Bottom-r.Top, 0)
		win.SetPos(h, win.Bottom, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
		ready <- h
		win.Loop()
	}()
	h = <-ready
	t.Cleanup(func() { win.Post(h, win.WM_CLOSE, 0, 0) })
	return h, func() { n.Add(1); win.Repaint(h) }
}

type mirrorEnd struct {
	*mirrors
	arb   *arbiter
	taken atomic.Int32
	procs []*exec.Cmd
	mu    sync.Mutex
	sent  time.Time
	trips []time.Duration
}

func newMirrorEnd(l *link) *mirrorEnd {
	e := &mirrorEnd{arb: newArbiter(true)}
	e.arb.farScreen = win.Point{X: 1920, Y: 1080}
	e.mirrors = newMirrors(e.arb, l, func() (string, [3]byte) { return "Nikola", [3]byte{255, 90, 31} })
	e.mirrors.start = func() *exec.Cmd {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "CROSSHARE_MIRROR=quiet")
		e.procs = append(e.procs, c)
		return c
	}
	l.onVideo = func(up bool, f frame) {
		if f.typ == vidTaken {
			e.mu.Lock()
			e.taken.Add(1)
			if !e.sent.IsZero() {
				e.trips, e.sent = append(e.trips, time.Since(e.sent)), time.Time{}
			}
			e.mu.Unlock()
		}
		e.mirrors.video(up, f)
	}
	l.onFrame = func(f frame) {
		switch f.typ {
		case msgWindows:
			e.otherIsAble(f.body[0] != 0)
		case msgWindow:
			e.received(f.body)
		case msgWindowIn:
			e.input(f.body)
		}
	}
	l.onUp, l.onDown = func(bool) { e.connected() }, func() { e.disconnected() }
	return e
}

func mirrorPair(t *testing.T) (a, b *mirrorEnd) {
	t.Helper()
	la, lb := newTestLink(t, "correct-key-correct-key"), newTestLink(t, "correct-key-correct-key")
	a, b = newMirrorEnd(la), newMirrorEnd(lb)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go lb.dial(ctx, listenOn(t, la)) // so the one that films has to ask for the third connection
	able := func(e *mirrorEnd) bool { e.mirrors.mu.Lock(); defer e.mirrors.mu.Unlock(); return e.able }
	if !eventually(5*time.Second, func() bool { return able(a) && able(b) }) {
		t.Fatal("no connection")
	}
	return a, b
}

func (e *mirrorEnd) show(h win.HWND) uint32 {
	r := win.FrameBounds(h)
	o := &outWindow{id: 77, hwnd: h, home: r}
	e.tell(winOrder{Do: "open", ID: 77, W: r.Right - r.Left, H: r.Bottom - r.Top, X: 100, Y: 10, Title: "Proba"})
	e.send(o)
	return 77
}

// cpuOf is the processor time the newest helper has used.
func cpuOf(e *mirrorEnd) time.Duration {
	h, err := syscall.OpenProcess(0x1000, false, uint32(e.procs[len(e.procs)-1].Process.Pid))
	if err != nil {
		return 0
	}
	defer syscall.CloseHandle(h)
	var a, b, k, u syscall.Filetime
	syscall.GetProcessTimes(h, &a, &b, &k, &u)
	return time.Duration(int64(k.HighDateTime)<<32+int64(k.LowDateTime)+int64(u.HighDateTime)<<32+int64(u.LowDateTime)) * 100
}

func (e *mirrorEnd) running() bool {
	e.mirrors.mu.Lock()
	defer e.mirrors.mu.Unlock()
	return e.helper != nil
}

func TestWindowIsShownAndComesBack(t *testing.T) {
	a, b := mirrorPair(t)
	if a.running() || b.running() || a.link.hasVideo() {
		t.Error("something runs although no window is shown")
	}
	h, tick := movingWindow(t, "CSProzor", win.Rect{Left: 200, Top: 120, Right: 1000, Bottom: 720})
	home := win.FrameBounds(h)
	a.prepare()
	a.tell(winOrder{Do: "soon"})
	time.Sleep(400 * time.Millisecond) // as long as a hand needs from near the edge to beyond it
	start := time.Now()
	id := a.show(h)
	if !eventually(6*time.Second, func() bool { return a.taken.Load() > 0 }) {
		t.Skip("no picture arrived; this computer may have no graphics card for it")
	}
	t.Logf("first picture after %v", time.Since(start).Round(time.Millisecond))
	time.Sleep(200 * time.Millisecond)
	for range 60 {
		a.mu.Lock()
		a.sent = time.Now()
		a.mu.Unlock()
		tick()
		time.Sleep(16 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	a.mu.Lock()
	slices.Sort(a.trips)
	t.Logf("%d pictures; from the change of the window to the answer that it is shown: middle %v, 95%% %v", len(a.trips), a.trips[len(a.trips)/2], a.trips[len(a.trips)*95/100])
	trips := len(a.trips)
	a.mu.Unlock()
	if trips < 30 {
		t.Errorf("only %d of 60 changes were shown", trips)
	}
	still, busy := a.taken.Load(), [2]time.Duration{cpuOf(a), cpuOf(b)}
	time.Sleep(1500 * time.Millisecond)
	t.Logf("while nothing changes the helpers use %.1f%% and %.1f%% of one core", (cpuOf(a)-busy[0]).Seconds()/1.5*100, (cpuOf(b)-busy[1]).Seconds()/1.5*100)
	if n := a.taken.Load() - still; n > 2 {
		t.Errorf("%d pictures travelled although nothing changed", n)
	}

	var pic win.HWND
	eventually(time.Second, func() bool {
		b.mirrors.mu.Lock()
		defer b.mirrors.mu.Unlock()
		pic = b.in[id].hwnd
		return pic != 0
	})
	t.Run("clicks and keys arrive in the right place", func(t *testing.T) {
		k := float64(win.SystemDPI()) / 96
		x, y := int32(4*k)+150, int32(34*k)+90
		at := uintptr(y)<<16 | uintptr(x)
		win.Post(pic, win.WM_LBUTTONDOWN, 1, at)
		win.Post(pic, win.WM_LBUTTONUP, 0, at)
		win.Post(pic, win.WM_KEYDOWN, 'Q', 0x10<<16|1)
		win.Post(pic, win.WM_KEYUP, 'Q', 0xC0<<24|0x10<<16|1)
		var q []event
		if !eventually(time.Second, func() bool {
			a.arb.mu.Lock()
			defer a.arb.mu.Unlock()
			q = slices.DeleteFunc(slices.Clone(a.arb.p[remote].queue), func(e event) bool { return e.kind != evButton && e.kind != evKey })
			return len(q) >= 4
		}) {
			t.Fatalf("only %d events arrived", len(q))
		}
		want := win.Point{X: home.Left + 150, Y: home.Top + 90}
		if q[0].kind != evButton || !q[0].down || q[0].pt != want || q[0].win != h || q[1].down {
			t.Errorf("the click arrived as %+v, want %v", q[0], want)
		}
		if q[2].kind != evKey || q[2].vk != 'Q' || q[2].scan != 0x10 || !q[2].down || q[3].down {
			t.Errorf("the key arrived as %+v", q[2])
		}
	})
	t.Run("the window follows the size of its picture", func(t *testing.T) {
		r := win.WindowRect(pic)
		win.SetPos(pic, 0, 0, 0, r.Right-r.Left-120, r.Bottom-r.Top-80, 0x4|win.SWP_NOMOVE|win.SWP_NOACTIVATE)
		win.Post(pic, win.WM_EXITSIZEMOVE, 0, 0)
		if !eventually(2*time.Second, func() bool {
			n := win.FrameBounds(h)
			return n.Right-n.Left == home.Right-home.Left-120 && n.Bottom-n.Top == home.Bottom-home.Top-80
		}) {
			t.Errorf("the window is %v, it was %v", win.FrameBounds(h), home)
		}
		before := a.taken.Load()
		tick()
		if !eventually(2*time.Second, func() bool { return a.taken.Load() > before }) {
			t.Error("the film stopped after the change of size")
		}
	})
	t.Run("a broken connection is made again", func(t *testing.T) {
		a.link.closeVideo()
		if !eventually(3*time.Second, func() bool { return !a.link.hasVideo() }) || !eventually(5*time.Second, a.link.hasVideo) {
			t.Fatal("no new connection")
		}
		before := a.taken.Load()
		if !eventually(2*time.Second, func() bool { tick(); return a.taken.Load() > before }) {
			t.Error("the film did not go on")
		}
	})
	t.Run("closing the picture gives the window back", func(t *testing.T) {
		win.Post(pic, win.WM_CLOSE, 0, 0)
		if !eventually(2*time.Second, func() bool { return !a.busy() && !b.busy() }) {
			t.Fatal("the window is still over there")
		}
		if !eventually(time.Second, func() bool { return win.FrameBounds(h) == home }) {
			t.Errorf("the window is at %v, it was at %v", win.FrameBounds(h), home)
		}
		if !eventually(6*time.Second, func() bool {
			return !a.running() && !b.running() && !a.link.hasVideo() && !b.link.hasVideo() && a.procs[0].ProcessState != nil && b.procs[0].ProcessState != nil
		}) {
			t.Error("something still runs")
		}
	})
	t.Run("the list gives it back too", func(t *testing.T) {
		a.show(h)
		if !eventually(3*time.Second, func() bool { return len(b.list()) == 1 }) {
			t.Fatal("not on the list")
		}
		if x, y := a.list()[0], b.list()[0]; x.ID != id || !x.Mine || y.ID != id || y.Mine || y.Title != "Proba" {
			t.Errorf("the lists say %+v and %+v", x, y)
		}
		a.callBack(id)
		a.callBack(id) // a second click does nothing
		if !eventually(2*time.Second, func() bool { return !a.busy() && !b.busy() && win.FrameBounds(h) == home }) {
			t.Errorf("the window is at %v, it was at %v", win.FrameBounds(h), home)
		}
	})

	t.Run("a shortcut sends it and brings it back", func(t *testing.T) {
		b.mirrors.on = true
		if got := a.toss(local, h); got != "Ovaj prozor ne može da pređe" { // it belongs to this very program
			t.Errorf("said %q", got)
		}
		other := openWindow(t, "CSPrecica")
		was := win.FrameBounds(other.hwnd)
		if got := a.toss(local, other.hwnd); got != "Prozor je na drugom ekranu" {
			t.Fatalf("said %q", got)
		}
		var shown win.HWND
		if !eventually(4*time.Second, func() bool {
			b.mirrors.mu.Lock()
			defer b.mirrors.mu.Unlock()
			for _, w := range b.in {
				shown = w.hwnd
			}
			return shown != 0 && win.IsVisible(shown)
		}) {
			t.Fatal("it is not shown")
		}
		area := win.WorkArea(win.Point{})
		if !eventually(2*time.Second, func() bool {
			r := win.WindowRect(shown)
			return max(r.Left+r.Right-area.Left-area.Right, area.Left+area.Right-r.Left-r.Right) < 12
		}) {
			t.Errorf("it is at %v, not in the middle of %v", win.WindowRect(shown), area)
		}
		if got := b.toss(local, shown); got != "Prozor je vraćen" { // whoever looks at the picture may send it home too
			t.Errorf("said %q", got)
		}
		if !eventually(2*time.Second, func() bool { return !a.busy() && !b.busy() && win.FrameBounds(other.hwnd) == was }) {
			t.Errorf("it is at %v, it was at %v", win.FrameBounds(other.hwnd), was)
		}
	})
}
func TestStrangeWindowOrdersAreRefused(t *testing.T) {
	e := newMirrorEnd(newTestLink(t, "correct-key-correct-key"))
	for _, s := range []string{`{"Do":"open","ID":1,"W":0,"H":5}`, `{"Do":"open","ID":1,"W":99999,"H":5}`, `{"Do":"close","ID":5}`, `{"Do":"home","ID":5}`, `{`, `{"Do":"size","ID":5,"W":100,"H":100}`} {
		e.received([]byte(s))
	}
	in := append(binary.BigEndian.AppendUint32(nil, 5), make([]byte, windowInSize-4)...)
	in[12] = byte(evKey)
	e.input(in)
	e.input(in[:5])
	if e.busy() || e.running() || e.arb.p[remote].pending != 0 {
		t.Error("an order about nothing did something")
	}
	if unpack(pack(make([]byte, 100)), 200) != nil || len(unpack(pack(make([]byte, 100)), 100)) != 100 {
		t.Error("pictures of the wrong size are taken")
	}
}

func TestHeldWindowFollows(t *testing.T) {
	a := newArbiter(true)
	a.present = true
	var last win.Point
	moved, ended, back := make(chan struct{}, 100), make(chan struct{}), make(chan struct{})
	hold := func() {
		a.holdWindow(remote, func(p win.Point) { last = p; moved <- struct{}{} }, func() { close(ended) }, func() { close(back) })
	}
	a.p[remote].pos = win.Point{X: 500, Y: 500}
	hold()
	<-moved
	a.remoteInput(event{kind: evMove, dx: 30, dy: 5})
	<-moved
	a.remoteInput(event{kind: evButton, down: false})
	<-ended
	if last != (win.Point{X: 530, Y: 505}) || a.p[remote].pending != 0 {
		t.Errorf("the window is at %v, %d events wait", last, a.p[remote].pending)
	}
	// Over the edge again: the window goes back with the person.
	ended = make(chan struct{})
	a.edgePush = 10
	a.p[remote].pos.X = win.VirtualScreen().Right - 1
	hold()
	a.remoteInput(event{kind: evMove, dx: 40})
	select {
	case <-back:
	case <-time.After(time.Second):
		t.Error("the window stayed")
	}
	if a.present {
		t.Error("the person stayed")
	}
}

// TestStripPicture draws the strip over a window. With CROSSHARE_PICTURE it
// also leaves the picture in that folder.
func TestStripPicture(t *testing.T) {
	c := stripPicture(texts{}, 900, 224, 1, "Nikola", "Izveštaj za decembar - Word", [3]byte{255, 90, 31}, true)
	if c.w != 900 || c.px[(5*900+895)*4+2] != 20 || c.px[(200*900+5)*4+2] != 255 {
		t.Error("the strip is not painted")
	}
	if dir := os.Getenv("CROSSHARE_PICTURE"); dir != "" {
		savePicture(t, filepath.Join(dir, "traka.png"), c)
		savePicture(t, filepath.Join(dir, "traka-usko.png"), stripPicture(texts{}, 420, 34, 1, "Mina", "Nova kartica - Google Chrome", [3]byte{47, 155, 255}, false))
	}
}

func savePicture(t *testing.T, path string, c *canvas) {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	for i := 0; i < len(c.px); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.px[i+2], c.px[i+1], c.px[i], c.px[i+3]
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, m)
}

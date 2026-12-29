package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"crosshare/internal/win"
)

// TestWindowDesktop drags a real window over the edge and works in its picture.
// The whole program runs on this side; the other side is a second set of
// helpers, whose picture lies behind the other windows. It moves the mouse.
// Run it with CROSSHARE_DESKTOP_TEST=1.
func TestWindowDesktop(t *testing.T) {
	if os.Getenv("CROSSHARE_DESKTOP_TEST") == "" {
		t.Skip("set CROSSHARE_DESKTOP_TEST=1 to run")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := win.CursorPos()
	w := openWindow(t, "CSTestA")
	cfg := defaultConfig()
	cfg.Port, cfg.Key, cfg.bind, cfg.Discover = 23997, "desktop-test-key-123", "127.0.0.1", false
	n, err := startNode(cfg, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.stop()
	l := newTestLink(t, cfg.Key)
	far := newMirrorEnd(l)
	r := &remotePerson{l: l}
	orders := l.onFrame
	l.onFrame = func(f frame) {
		r.mu.Lock()
		r.frames = append(r.frames, f)
		r.mu.Unlock()
		switch f.typ {
		case msgEnter:
			far.arb.remoteEnter(decodeY(f.body))
		case msgInput:
			far.arb.remoteInput(decodeInput(f.body))
		default:
			orders(f)
		}
	}
	var menus [][]menuAt
	pictures := map[uint64]int{}
	watch := l.onVideo
	l.onVideo = func(up bool, f frame) {
		r.mu.Lock()
		switch f.typ {
		case vidPopups:
			var m []menuAt
			json.Unmarshal(f.body[4:], &m)
			menus = append(menus, m)
		case vidPopup:
			pictures[binary.BigEndian.Uint64(f.body[4:])]++
		}
		r.mu.Unlock()
		watch(up, f)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer l.stop()
	go l.dial(ctx, "127.0.0.1:23997")
	if !eventually(5*time.Second, func() bool { n.wins.mu.Lock(); defer n.wins.mu.Unlock(); return n.wins.able }) {
		t.Fatal("no connection")
	}
	me := localPerson{n.arb}
	b := win.VirtualScreen()
	defer func() {
		win.Send(buttonInput(0, false)) // whatever happens
		me.move(start)
	}()
	home := win.FrameBounds(w.hwnd)

	t.Run("look here", func(t *testing.T) {
		me.move(w.point("Edit"))
		click(me)
		time.Sleep(150 * time.Millisecond)
		w.clear()
		me.key(0xA2, false)
		me.key(0xA4, false)
		me.key('A', false)
		seen := eventually(time.Second, func() bool { f := r.got(msgSee); return len(f) == 1 && f[0].body[0] == 1 && n.arb.view().see[local] })
		me.key(0xA4, true)
		me.key(0xA2, true)
		me.key('A', false) // a held key goes on repeating
		me.key('A', true)
		if !seen {
			t.Error("the keys did nothing")
		}
		if !eventually(time.Second, func() bool { f := r.got(msgSee); return len(f) == 2 && f[1].body[0] == 0 && !n.arb.view().see[local] }) {
			t.Error("it does not end")
		}
		me.key('B', false)
		me.key('B', true)
		if !eventually(time.Second, func() bool { return w.text() == "b" }) {
			t.Errorf("the window got %q, not only the b", w.text())
		}
	})
	drag := func() {
		at := win.Point{X: home.Left + 200, Y: home.Top + 15}
		me.move(at)
		time.Sleep(50 * time.Millisecond)
		me.button(true)
		time.Sleep(80 * time.Millisecond)
		for x := at.X; x < b.Right-1; x += 40 {
			me.move(win.Point{X: min(x, b.Right-1), Y: at.Y + 100})
			time.Sleep(8 * time.Millisecond)
		}
		before := len(r.got(msgEnter))
		for i := 0; i < 150 && len(r.got(msgEnter)) == before; i++ {
			me.nudge(12, 0)
			time.Sleep(10 * time.Millisecond)
		}
	}
	drag()
	var id uint32
	var pic win.HWND
	if !eventually(3*time.Second, func() bool {
		far.mirrors.mu.Lock()
		defer far.mirrors.mu.Unlock()
		for i, x := range far.in {
			id, pic = i, x.hwnd
		}
		return pic != 0
	}) {
		n.arb.mu.Lock()
		defer n.arb.mu.Unlock()
		me := n.arb.p[local]
		t.Fatalf("the window did not cross; crossings %d, cursor %v, it is at %v, moving %x, buttons %d, waiting %d, owner %d", len(r.got(msgEnter)), win.CursorPos(), win.WindowRect(w.hwnd), win.MovingWindow(win.CursorPos()), me.buttons, me.pending, n.arb.cursorOwner)
	}
	place := win.WindowRect(pic)
	me.nudge(-200, 60)
	if !eventually(time.Second, func() bool { p := win.WindowRect(pic); return p.Left < place.Left && p.Top > place.Top }) {
		t.Error("the picture does not follow the hand")
	}
	me.button(false)
	time.Sleep(300 * time.Millisecond)
	if win.KeyIsDown(1) {
		t.Error("the button is still down here")
	}
	if f := win.FrameBounds(w.hwnd); f.Left < b.Left || f.Right > b.Right || f.Bottom > b.Bottom || f.Right-f.Left != home.Right-home.Left || f.Bottom-f.Top != home.Bottom-home.Top {
		t.Errorf("the window is at %v, it was at %v", f, home)
	}

	// post does something in the picture, at a point of the screen where the
	// real window has it.
	k := float64(win.SystemDPI()) / 96
	post := func(m uint32, a uintptr, p win.Point) {
		f := win.FrameBounds(w.hwnd)
		x, y := p.X-f.Left+int32(4*k), p.Y-f.Top+int32(34*k)
		win.Post(pic, m, a, uintptr(uint32(uint16(y))<<16|uint32(uint16(x))))
	}
	tap := func(p win.Point) {
		post(win.WM_LBUTTONDOWN, 1, p)
		time.Sleep(40 * time.Millisecond)
		post(win.WM_LBUTTONUP, 0, p)
		time.Sleep(120 * time.Millisecond)
	}
	keys := func(s string) {
		for _, c := range s {
			win.Post(pic, win.WM_KEYDOWN, uintptr(c), 1)
			win.Post(pic, win.WM_KEYUP, uintptr(c), 0xC0000001)
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Run("a click in the picture presses the button, although other windows cover it", func(t *testing.T) {
		before := w.clicks()
		for range 3 {
			tap(w.point("Button"))
		}
		if !eventually(time.Second, func() bool { return w.clicks() == before+3 }) {
			t.Errorf("%d of 3 clicks arrived", w.clicks()-before)
		}
	})
	t.Run("typing", func(t *testing.T) {
		tap(w.point("Edit"))
		w.clear()
		keys("CROSHARE1234567890")
		if !eventually(2*time.Second, func() bool { return w.text() == "croshare1234567890" }) {
			t.Errorf("the window got %q", w.text())
		}
	})
	t.Run("a menu is shown and can be used", func(t *testing.T) {
		at := w.point("Button")
		post(win.WM_RBUTTONDOWN, 2, at)
		post(win.WM_RBUTTONUP, 0, at)
		var m menuAt
		if !eventually(2*time.Second, func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(menus) == 0 || len(menus[len(menus)-1]) == 0 {
				return false
			}
			m = menus[len(menus)-1][0]
			return pictures[m.N] > 0
		}) {
			r.mu.Lock()
			defer r.mu.Unlock()
			t.Fatalf("no menu arrived; lists %v, pictures %v", menus, pictures)
		}
		f := win.FrameBounds(w.hwnd)
		tap(win.Point{X: f.Left + m.X + m.W/2, Y: f.Top + m.Y + m.H*3/4})
		if !eventually(time.Second, func() bool { return w.text() == "stavka 2" }) {
			t.Errorf("the menu gave %q", w.text())
		}
		if !eventually(2*time.Second, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(menus[len(menus)-1]) == 0 }) {
			t.Error("the menu is still shown")
		}
	})
	t.Run("the title in the picture moves the picture, not the window", func(t *testing.T) {
		f := win.FrameBounds(w.hwnd)
		tap(win.Point{X: f.Left + 200, Y: f.Top + 15})
		if !eventually(time.Second, func() bool {
			return slices.ContainsFunc(r.got(msgWindow), func(f frame) bool { return strings.Contains(string(f.body), `"grab"`) })
		}) {
			t.Error("the other side was not told")
		}
		if win.FrameBounds(w.hwnd) != f || win.KeyIsDown(1) {
			t.Error("the window itself was moved")
		}
	})
	t.Run("the local person works while the other uses the picture", func(t *testing.T) {
		l.input(frame{msgLeave, encodeY(0.5)})
		eventually(time.Second, func() bool { n.arb.mu.Lock(); defer n.arb.mu.Unlock(); return !n.arb.away })
		o := openWindow(t, "CSTestB")
		me.move(o.point("Edit"))
		click(me)
		tap(w.point("Edit"))
		w.clear()
		o.clear()
		done := make(chan struct{})
		go func() { keys("0123456789012345678901234"); close(done) }()
		typeText(me, "THEQUICKBROWNFOX", 60*time.Millisecond)
		<-done
		if !eventually(2*time.Second, func() bool { return w.text() == "0123456789012345678901234" && o.text() == "thequickbrownfox" }) {
			t.Errorf("the picture %q, the local window %q", w.text(), o.text())
		}
	})
	t.Run("the window comes home", func(t *testing.T) {
		win.Post(pic, win.WM_CLOSE, 0, 0)
		if !eventually(2*time.Second, func() bool { return !n.wins.busy() && !far.busy() }) {
			t.Fatal("the window is still over there")
		}
		time.Sleep(200 * time.Millisecond)
		if at := w.point("Button"); win.RootAt(at) != w.hwnd {
			t.Error("the window is not in front")
		}
		if _, still := far.in[id]; still {
			t.Error("it is not forgotten")
		}
		// Windows draws a yellow frame around a window while it is filmed.
		f := win.FrameBounds(w.hwnd)
		if !eventually(2*time.Second, func() bool {
			yellow := 0
			px := win.Grab(win.Rect{Left: f.Left - 6, Top: f.Top + 50, Right: f.Left + 6, Bottom: f.Bottom - 50})
			for i := 0; i < len(px); i += 4 {
				if px[i+2] > 220 && px[i+1] > 160 && px[i] < 110 {
					yellow++
				}
			}
			return yellow < 50
		}) {
			t.Error("the yellow frame is still there")
		}
	})

	// shown sends a window over without dragging it.
	shown := func(t *testing.T, h win.HWND) (uint32, win.HWND) {
		t.Helper()
		f := win.FrameBounds(h)
		o := &outWindow{id: uint32(h), hwnd: h, home: f}
		n.wins.tell(winOrder{Do: "open", ID: o.id, W: f.Right - f.Left, H: f.Bottom - f.Top, X: 100, Y: 10, Title: "Proba"})
		n.wins.send(o)
		var p win.HWND
		if !eventually(5*time.Second, func() bool {
			far.mirrors.mu.Lock()
			defer far.mirrors.mu.Unlock()
			if x := far.in[o.id]; x != nil {
				p = x.hwnd
			}
			return p != 0
		}) {
			t.Fatal("the window is not shown")
		}
		time.Sleep(500 * time.Millisecond)
		return o.id, p
	}
	t.Run("the other person carries the window back", func(t *testing.T) {
		_, p := shown(t, w.hwnd)
		win.SetPos(p, win.Topmost, 300, 300, 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE)
		me.move(win.Point{X: 500, Y: 316})
		time.Sleep(50 * time.Millisecond)
		me.button(true)
		for range 8 {
			me.nudge(6, 3)
			time.Sleep(15 * time.Millisecond)
		}
		if win.MovingWindow(win.CursorPos()) != p {
			me.button(false)
			t.Fatal("the picture cannot be moved by its strip")
		}
		far.arb.mu.Lock()
		far.arb.connected, far.arb.away, far.arb.cursorOwner = true, false, local
		far.arb.p[local].buttons, far.arb.p[local].pending = 1, 0
		far.arb.enter = func(y float64) { l.input(frame{msgEnter, encodeY(y)}) }
		far.arb.mu.Unlock()
		if !far.push(win.CursorPos()) {
			t.Error("the picture was not noticed")
		}
		me.button(false)
		holding := func() bool { n.arb.mu.Lock(); defer n.arb.mu.Unlock(); return n.arb.hold != nil }
		if !eventually(2*time.Second, holding) || n.wins.busy() {
			t.Fatal("the window did not come back in their hand")
		}
		time.Sleep(100 * time.Millisecond)
		before := win.WindowRect(w.hwnd)
		l.input(frame{msgInput, encodeInput(event{kind: evMove, dx: -400, dy: -100})})
		if !eventually(time.Second, func() bool { r := win.WindowRect(w.hwnd); return r.Left == before.Left-400 && r.Top == before.Top-100 }) {
			t.Errorf("the window went from %v to %v", before, win.WindowRect(w.hwnd))
		}
		l.input(frame{msgInput, encodeInput(event{kind: evButton})})
		if !eventually(time.Second, func() bool { return !holding() }) {
			t.Error("the window was not let go")
		}
		l.input(frame{typ: msgExit})
	})
	t.Run("a browser", func(t *testing.T) {
		const chrome = `C:\Program Files\Google\Chrome\Application\chrome.exe`
		if _, err := os.Stat(chrome); err != nil {
			t.Skip("Chrome is not installed")
		}
		dir, _ := os.MkdirTemp("", "crosshare-chrome-")
		page := filepath.Join(dir, "p.html")
		os.WriteFile(page, []byte(`<title>CSChrome=</title><textarea id=t style="width:95%;height:40vh"></textarea><select id=s style="font-size:30px"><option>prva<option>druga<option>treca</select><script>let t=document.getElementById("t");t.oninput=()=>document.title="CSChrome="+t.value;let n=0;addEventListener("wheel",e=>{n+=Math.sign(e.deltaY);document.title="CSChrome=wheel"+n})</script>`), 0o600)
		c := exec.Command(chrome, "--user-data-dir="+filepath.Join(dir, "u"), "--no-first-run", "--no-default-browser-check", "--window-position=700,150", "--window-size=700,500", "--app=file:///"+filepath.ToSlash(page))
		if err := c.Start(); err != nil {
			t.Skip(err)
		}
		defer func() { c.Process.Kill(); c.Wait(); time.Sleep(700 * time.Millisecond); os.RemoveAll(dir) }()
		h := windowNamed(t, func(s string) bool { return strings.HasPrefix(s, "CSChrome=") })
		time.Sleep(time.Second)
		_, p := shown(t, h)
		win.SetPos(h, win.Bottom, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE)
		f := win.FrameBounds(h)
		at := func(m uint32, a uintptr, x, y int32) {
			win.Post(p, m, a, uintptr(uint32(uint16(y+int32(34*k)))<<16|uint32(uint16(x+int32(4*k)))))
		}
		at(win.WM_LBUTTONDOWN, 1, 200, 130)
		time.Sleep(40 * time.Millisecond)
		at(win.WM_LBUTTONUP, 0, 200, 130)
		time.Sleep(300 * time.Millisecond)
		for _, c := range "PREKOSLIKE123" {
			win.Post(p, win.WM_KEYDOWN, uintptr(c), 1)
			win.Post(p, win.WM_KEYUP, uintptr(c), 0xC0000001)
			time.Sleep(20 * time.Millisecond)
		}
		if !eventually(2*time.Second, func() bool { return win.Title(h) == "CSChrome=prekoslike123" }) {
			t.Errorf("typed into the page: %q", win.Title(h))
		}
		// The list of a page is a window of its own.
		r.mu.Lock()
		menus = nil
		r.mu.Unlock()
		sy := (f.Bottom - f.Top) * 40 / 100
		for y := sy; y < sy+120; y += 20 {
			at(win.WM_LBUTTONDOWN, 1, 40, y)
			at(win.WM_LBUTTONUP, 0, 40, y)
			if eventually(300*time.Millisecond, func() bool {
				r.mu.Lock()
				defer r.mu.Unlock()
				return len(menus) > 0 && len(menus[len(menus)-1]) > 0 && pictures[menus[len(menus)-1][0].N] > 0
			}) {
				break
			}
		}
		r.mu.Lock()
		if len(menus) == 0 {
			t.Error("the list of the page is not shown")
		} else {
			t.Logf("the list is at %v", menus[len(menus)-1])
		}
		r.mu.Unlock()
		if part := win.HitTest(h, win.Point{X: f.Left + 300, Y: f.Top + 12}); part != win.HTCAPTION {
			t.Logf("the title of the browser is %d", part)
		}
		// Windows brings nothing to the front while a list is open on the same
		// computer, which only happens in this test.
		win.Post(p, win.WM_KEYDOWN, 0x1B, 1<<16|1)
		win.Post(p, win.WM_KEYUP, 0x1B, 0xC0010001)
		if !eventually(2*time.Second, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(menus) > 0 && len(menus[len(menus)-1]) == 0 }) {
			t.Error("Esc did not close the list")
		}
		win.SetPos(p, win.Topmost, 300, 300, 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE)
		time.Sleep(400 * time.Millisecond)
		if q := (win.Point{X: 500, Y: 316}); win.RootAt(q) != p {
			t.Errorf("the picture is at %v, but %q is in front", win.WindowRect(p), win.Title(win.RootAt(q)))
		}
		if dir := os.Getenv("CROSSHARE_PICTURE"); dir != "" { // the picture with its strip
			at := win.WindowRect(p)
			savePicture(t, filepath.Join(dir, "prozor.png"), &canvas{int(at.Right - at.Left), int(at.Bottom - at.Top), win.Grab(at)})
		}
		win.Post(p, win.WM_CLOSE, 0, 0)
		eventually(2*time.Second, func() bool { return !n.wins.busy() })
	})
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"crosshare/internal/win"
)

// This test drives the real desktop: it runs the whole program, plays the other
// computer over a real encrypted connection, and plays the local person with
// marked input. It only clicks and types in windows it opened.
// Run it with CROSSHARE_DESKTOP_TEST=1.

func TestMain(m *testing.M) {
	if os.Getenv("CROSSHARE_BURN") != "" {
		burn()
		return
	}
	if os.Getenv("CROSSHARE_DRAG") != "" {
		runDragHelper(os.Stdin, os.Stdout)
		return
	}
	if os.Getenv("CROSSHARE_MIRROR") != "" {
		runMirrorHelper(os.Stdin, os.Stdout)
		return
	}
	if f := os.Getenv("CROSSHARE_TEST_SOURCE"); f != "" {
		dragSource(f)
		return
	}
	if s := os.Getenv("CROSSHARE_LIVES"); s != "" { // a program that ends after a while, for guard_test.go
		var ms, code int
		fmt.Sscanf(s, "%d %d", &ms, &code)
		time.Sleep(time.Duration(ms) * time.Millisecond)
		os.Exit(code)
	}
	if f := os.Getenv("CROSSHARE_LOCK"); f != "" {
		lockProbe(f)
		return
	}
	if n := os.Getenv("CROSSHARE_HOLD"); n != "" {
		hold(n)
		return
	}
	win.DPIAware()
	if n := os.Getenv("CROSSHARE_TEST_WINDOW"); n != "" {
		runtime.LockOSThread()
		testWindow(n)
		return
	}
	os.Exit(m.Run())
}

// testWindow has a text field on top and a button that counts clicks.
func testWindow(name string) {
	go func() { // never outlive the test, even if it is killed
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	x := int32(40)
	if name == "CSTestB" {
		x = 700
	}
	clicks := 0
	slow := time.Duration(0) // how long the window thinks about a click
	proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		switch m {
		case 0x0111: // WM_COMMAND
			if w>>16 == 0 && l != 0 && win.HWND(l) == win.Child(win.HWND(h), "Button") {
				clicks++
				win.SetControlText(win.HWND(h), fmt.Sprintf("%s %d", name, clicks))
			}
		case 0x007B: // WM_CONTEXTMENU, from the button
			if n := win.Menu(win.HWND(h), "Prva stavka", "Druga stavka"); n > 0 {
				win.SetControlText(win.Child(win.HWND(h), "Edit"), fmt.Sprintf("stavka %d", n))
			}
			return 0
		case msgSlow:
			slow = time.Duration(w) * time.Millisecond
			return 0
		case win.WM_MOUSEACTIVATE:
			time.Sleep(slow)
		case win.WM_DESTROY:
			os.Exit(0)
		}
		return win.DefProc(h, m, w, l)
	})
	win.Class("CrosShareTest", proc)
	h := win.Create(8, "CrosShareTest", name+" 0", 0x00CF0000, x, 150, 600, 400, 0)
	win.Create(0, "EDIT", "", 0x50200044, 0, 0, 580, 200, h)
	win.Create(0, "BUTTON", "klik", 0x50000000, 0, 210, 580, 140, h)
	win.Show(h, 4)
	win.Loop()
}

const msgSlow = win.WM_APP + 7

type testWin struct {
	hwnd win.HWND
	name string
}

func (w testWin) text() string { return win.ControlText(win.Child(w.hwnd, "Edit")) }
func (w testWin) clear()       { win.SetControlText(win.Child(w.hwnd, "Edit"), "") }
func (w testWin) clicks() (n int) {
	fmt.Sscanf(strings.TrimPrefix(win.Title(w.hwnd), w.name), "%d", &n)
	return n
}
func (w testWin) point(class string) win.Point {
	r := win.WindowRect(win.Child(w.hwnd, class))
	return win.Point{X: (r.Left + r.Right) / 2, Y: (r.Top + r.Bottom) / 2}
}

func openWindow(t *testing.T, name string) testWin {
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "CROSSHARE_TEST_WINDOW="+name)
	if _, err := c.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	for i := 0; i < 100; i++ {
		for _, h := range win.Windows() {
			if strings.HasPrefix(win.Title(h), name+" ") && win.Child(h, "Button") != 0 {
				return testWin{h, name}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("test window did not open")
	return testWin{}
}

// localPerson makes input that the program treats as physical.
type localPerson struct{ arb *arbiter }

func (localPerson) key(vk uint16, up bool) {
	f := uint32(0)
	if up {
		f = win.KeyUp
	}
	win.Send(win.Key(vk, 0, f, win.TestTag))
}

// move behaves like a real mouse: it reports a step from the real cursor, even
// while the person's own cursor is somewhere else.
func (m localPerson) move(p win.Point) {
	cur := win.CursorPos()
	m.arb.mu.Lock()
	from := cur
	if m.arb.cursorOwner == remote || m.arb.p[local].pending > 0 {
		from = m.arb.p[local].pos
	}
	m.arb.mu.Unlock()
	win.Send(win.MoveTo(win.Point{X: cur.X + p.X - from.X, Y: cur.Y + p.Y - from.Y}, win.TestTag))
}
func (localPerson) nudge(dx, dy int32) {
	win.Send(win.Mouse(dx, dy, 0, win.MouseMove, win.TestTag))
}
func (localPerson) button(down bool) {
	f := uint32(win.MouseLeftUp)
	if down {
		f = win.MouseLeftDown
	}
	win.Send(win.Mouse(0, 0, 0, f, win.TestTag))
}

// remotePerson plays the other computer.
type remotePerson struct {
	l      *link
	pos    win.Point
	mu     sync.Mutex
	frames []frame
}

func (r *remotePerson) input(e event) { r.l.input(frame{msgInput, encodeInput(e)}) }
func (r *remotePerson) key(vk uint16, up bool) {
	r.input(event{kind: evKey, vk: vk, down: !up})
}
func (r *remotePerson) move(p win.Point) {
	r.input(event{kind: evMove, dx: p.X - r.pos.X, dy: p.Y - r.pos.Y})
	r.pos = p
}
func (r *remotePerson) button(down bool) { r.input(event{kind: evButton, down: down}) }
func (r *remotePerson) got(typ byte) []frame {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []frame
	for _, f := range r.frames {
		if f.typ == typ {
			out = append(out, f)
		}
	}
	return out
}

type typist interface {
	key(vk uint16, up bool)
	button(down bool)
	move(win.Point)
}

func click(p typist) {
	p.button(true)
	time.Sleep(30 * time.Millisecond)
	p.button(false)
}

func typeText(p typist, s string, gap time.Duration) {
	for _, c := range s {
		p.key(uint16(c), false)
		time.Sleep(gap / 2)
		p.key(uint16(c), true)
		time.Sleep(gap / 2)
	}
}

func eventually(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

func saveClipboard(t *testing.T) {
	formats := []uint32{win.CF_UNICODETEXT, win.ClipFormat("HTML Format"), win.ClipFormat("Rich Text Format"), win.CF_DIB, win.CF_HDROP}
	saved := map[uint32][]byte{}
	if !win.ClipOpen(0) {
		t.Skip("clipboard is busy")
	}
	for _, f := range formats {
		if win.ClipHas(f) {
			if b := win.ClipGet(f); len(b) > 0 {
				saved[f] = b
			}
		}
	}
	win.ClipClose()
	t.Cleanup(func() {
		if len(saved) > 0 && win.ClipOpen(0) {
			win.ClipEmpty()
			for f, b := range saved {
				win.ClipSet(f, b)
			}
			win.ClipClose()
		}
	})
}

func TestDesktop(t *testing.T) {
	if os.Getenv("CROSSHARE_DESKTOP_TEST") == "" {
		t.Skip("set CROSSHARE_DESKTOP_TEST=1 to run")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	saveClipboard(t)
	t.Cleanup(func() {
		if n := strangers.Load(); n > 0 {
			t.Logf("somebody used the real mouse or keyboard during the test, %d times, so failures may mean nothing", n)
		}
	})
	startPos := win.CursorPos()
	winA, winB := openWindow(t, "CSTestA"), openWindow(t, "CSTestB")

	cfg := config{Port: 23999, PeerSide: "right", Key: "desktop-test-key-123", CursorColor: "#ff5a1f", MyColor: "#2f9bff", PrefetchMB: 100, EdgePush: 50,
		// Only this computer, or Windows opens a firewall question that takes the
		// focus and receives the typed letters.
		bind: "127.0.0.1"}
	n, err := startNode(cfg, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.stop()
	r := &remotePerson{l: newTestLink(t, cfg.Key)}
	r.l.onFrame = func(f frame) { r.mu.Lock(); r.frames = append(r.frames, f); r.mu.Unlock() }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.l.dial(ctx, "127.0.0.1:23999")
	if !eventually(5*time.Second, func() bool { n.arb.mu.Lock(); defer n.arb.mu.Unlock(); return n.arb.connected && r.l.session() != nil }) {
		t.Fatal("no connection")
	}
	me := localPerson{n.arb}
	b := win.VirtualScreen()

	enter := func() {
		r.l.input(frame{msgEnter, encodeY(0.5)})
		r.pos = win.Point{X: b.Right - 1, Y: b.Top + int32(decodeY(encodeY(0.5))*float64(b.Bottom-b.Top))}
	}
	enter()
	focusBoth := func() {
		me.move(winA.point("Edit"))
		click(me)
		time.Sleep(100 * time.Millisecond)
		r.move(winB.point("Edit"))
		click(r)
		time.Sleep(200 * time.Millisecond)
		winA.clear()
		winB.clear()
	}
	both := func(f, g func()) {
		var wg sync.WaitGroup
		wg.Go(f)
		wg.Go(g)
		wg.Wait()
		eventually(3*time.Second, func() bool {
			n.arb.mu.Lock()
			defer n.arb.mu.Unlock()
			return n.arb.p[local].pending == 0 && n.arb.p[remote].pending == 0
		})
		time.Sleep(150 * time.Millisecond)
	}

	t.Run("typing at the same time", func(t *testing.T) {
		focusBoth()
		const x, y = "THEQUICKBROWNFOXJUMPSOVERTHELAZYDOG", "0123456789012345678901234567890123"
		before := n.arb.swaps
		both(func() { typeText(me, x, 110*time.Millisecond) }, func() { typeText(r, y, 130*time.Millisecond) })
		if a, b := winA.text(), winB.text(); a != strings.ToLower(x) || b != y {
			t.Errorf("local  %q\nremote %q", a, b)
		}
		t.Logf("focus changes: %d", n.arb.swaps-before)
	})
	t.Run("a window that is slow to come forward gets its letters", func(t *testing.T) {
		me.move(winB.point("Edit")) // something else is in front before the click
		click(me)
		time.Sleep(200 * time.Millisecond)
		win.Post(winA.hwnd, msgSlow, 300, 0)
		me.move(winA.point("Edit"))
		click(me)
		time.Sleep(60 * time.Millisecond) // and the other person does not wait
		r.move(winB.point("Edit"))
		click(r)
		time.Sleep(700 * time.Millisecond)
		win.Post(winA.hwnd, msgSlow, 0, 0)
		winA.clear()
		winB.clear()
		both(func() { typeText(me, "SPOR", 110*time.Millisecond) }, func() { typeText(r, "1234", 130*time.Millisecond) })
		if a, b := winA.text(), winB.text(); a != "spor" || b != "1234" {
			t.Errorf("local  %q\nremote %q", a, b)
		}
	})
	t.Run("fast typing at the same time", func(t *testing.T) {
		focusBoth()
		x, y := strings.Repeat("ABCDEFGHIJ", 8), strings.Repeat("0123456789", 8)
		both(func() { typeText(me, x, 40*time.Millisecond) }, func() { typeText(r, y, 40*time.Millisecond) })
		if a, b := winA.text(), winB.text(); a != strings.ToLower(x) || b != y {
			t.Errorf("local  %q\nremote %q", a, b)
		}
	})
	t.Run("shift belongs to one person", func(t *testing.T) {
		focusBoth()
		both(func() {
			me.key(0xA0, false)
			typeText(me, "SHIFTHELDDOWN", 100*time.Millisecond)
			me.key(0xA0, true)
		}, func() { typeText(r, "nothing1held2here3"[:0]+"0123456789012", 100*time.Millisecond) })
		if a, b := winA.text(), winB.text(); a != "SHIFTHELDDOWN" || b != "0123456789012" {
			t.Errorf("local  %q\nremote %q", a, b)
		}
	})
	t.Run("clicking at the same time", func(t *testing.T) {
		a0, b0 := winA.clicks(), winB.clicks()
		me.move(winA.point("Button"))
		r.move(winB.point("Button"))
		clicks := func(p typist, c int, gap time.Duration) func() {
			return func() {
				for range c {
					click(p)
					time.Sleep(gap)
				}
			}
		}
		both(clicks(me, 15, 170*time.Millisecond), clicks(r, 15, 190*time.Millisecond))
		if a, b := winA.clicks()-a0, winB.clicks()-b0; a != 15 || b != 15 {
			t.Errorf("local %d/15, remote %d/15", a, b)
		}
	})
	t.Run("one drags while the other clicks", func(t *testing.T) {
		b0 := winB.clicks()
		me.move(winA.point("Edit"))
		time.Sleep(50 * time.Millisecond)
		me.button(true)
		time.Sleep(150 * time.Millisecond) // both within 30 ms would count as simultaneous
		r.move(winB.point("Button"))
		click(r)
		time.Sleep(300 * time.Millisecond)
		during := winB.clicks() - b0
		me.button(false)
		if !eventually(time.Second, func() bool { return winB.clicks()-b0 == 1 }) || during != 0 {
			t.Errorf("clicks during drag %d, after %d", during, winB.clicks()-b0)
		}
	})
	t.Run("paste text from the other computer", func(t *testing.T) {
		focusBoth()
		const s = "Zdravo sa drugog računara: šđčćž"
		u, _ := syscall.UTF16FromString(s)
		var raw []byte
		for _, c := range u {
			raw = append(raw, byte(c), byte(c>>8))
		}
		r.l.bulk(frame{msgClip, encodeClip([]clipPart{{1, raw}})})
		time.Sleep(200 * time.Millisecond)
		r.key(0xA2, false)
		r.key('V', false)
		r.key('V', true)
		r.key(0xA2, true)
		if !eventually(2*time.Second, func() bool { return winB.text() == s }) {
			t.Errorf("pasted %q", winB.text())
		}
		if winA.text() != "" {
			t.Errorf("the local window got %q", winA.text())
		}
	})
	t.Run("copy text to the other computer", func(t *testing.T) {
		before := len(r.got(msgClip))
		r.key(0xA2, false)
		tap := func(k uint16) { r.key(k, false); r.key(k, true) }
		tap(0x24) // Ctrl+Home, then Ctrl+Shift+End selects everything
		r.key(0xA0, false)
		tap(0x23)
		r.key(0xA0, true)
		tap('C')
		r.key(0xA2, true)
		if !eventually(2*time.Second, func() bool { return len(r.got(msgClip)) > before }) {
			t.Fatal("nothing arrived")
		}
		parts, err := decodeClip(r.got(msgClip)[before].body)
		if want := len([]rune(winB.text()))*2 + 2; err != nil || parts[0].kind != 1 || len(parts[0].data) < want {
			t.Errorf("arrived %v, %d parts", err, len(parts))
		}
	})
	t.Run("paste files from the other computer", func(t *testing.T) {
		src := filepath.Join(t.TempDir(), "poklon.txt")
		os.WriteFile(src, []byte("sadržaj"), 0o600)
		remoteFiles := newTransfers(t.TempDir(), r.l.bulk)
		stop := make(chan struct{})
		go func() { // answers requests for the offered files
			for seen := 0; ; time.Sleep(5 * time.Millisecond) {
				select {
				case <-stop:
					return
				default:
				}
				if f := r.got(msgFetch); len(f) > seen {
					remoteFiles.frame(f[seen])
					seen++
				}
			}
		}()
		defer close(stop)
		remoteFiles.announce([]string{src})
		var got []string
		eventually(3*time.Second, func() bool {
			if !win.ClipHas(win.CF_HDROP) || !win.ClipOpen(0) {
				return false
			}
			got = win.ClipFiles()
			win.ClipClose()
			return len(got) > 0
		})
		if len(got) != 1 || filepath.Base(got[0]) != "poklon.txt" {
			t.Fatalf("clipboard has %q", got)
		}
		if b, _ := os.ReadFile(got[0]); string(b) != "sadržaj" {
			t.Errorf("file holds %q", b)
		}
	})
	t.Run("paste files into Explorer on demand", func(t *testing.T) {
		src := filepath.Join(t.TempDir(), "za explorer.txt")
		os.WriteFile(src, []byte("tek na paste"), 0o600)
		dst := filepath.Join(t.TempDir(), "CSTestFolder")
		os.Mkdir(dst, 0o700)
		n.prefetch.Store(-1) // nothing may travel before the paste
		remoteFiles := newTransfers(t.TempDir(), r.l.bulk)
		remoteFiles.nextID = 100
		fetches := len(r.got(msgFetch))
		remoteFiles.announce([]string{src})
		exec.Command("explorer.exe", dst).Run()
		var ex testWin
		if !eventually(8*time.Second, func() bool {
			for _, h := range win.Windows() {
				if strings.HasSuffix(win.Title(h), "CSTestFolder") {
					ex = testWin{hwnd: h}
				}
			}
			return ex.hwnd != 0
		}) {
			t.Fatal("Explorer did not open")
		}
		defer win.Post(ex.hwnd, win.WM_CLOSE, 0, 0)
		win.SetPos(ex.hwnd, ^win.HWND(0), 700, 150, 900, 600, 0x40)
		time.Sleep(time.Second)
		if len(r.got(msgFetch)) != fetches {
			t.Error("the file was requested before the paste")
		}
		r.move(win.Point{X: 1350, Y: 650})
		click(r)
		time.Sleep(200 * time.Millisecond)
		paste := func() {
			r.key(0xA2, false)
			r.key('V', false)
			r.key('V', true)
			r.key(0xA2, true)
		}
		paste()
		if !eventually(3*time.Second, func() bool { return len(r.got(msgFetch)) > fetches }) {
			t.Fatal("Ctrl+V did not start the download")
		}
		remoteFiles.frame(r.got(msgFetch)[fetches])
		if !eventually(3*time.Second, func() bool { return win.ClipHas(win.CF_HDROP) }) {
			t.Fatal("the files did not reach the clipboard")
		}
		paste()
		var got []byte
		if !eventually(5*time.Second, func() bool {
			got, _ = os.ReadFile(filepath.Join(dst, "za explorer.txt"))
			return string(got) == "tek na paste"
		}) {
			t.Errorf("pasted file holds %q", got)
		}
	})
	t.Run("typing in Chrome while the other types elsewhere", func(t *testing.T) {
		const chrome = `C:\Program Files\Google\Chrome\Application\chrome.exe`
		if _, err := os.Stat(chrome); err != nil {
			t.Skip("Chrome is not installed")
		}
		dir, _ := os.MkdirTemp("", "crosshare-chrome-")
		page := filepath.Join(dir, "p.html")
		os.WriteFile(page, []byte(`<title>CSChrome=</title><textarea id=t style="width:95%;height:90vh"></textarea><script>let t=document.getElementById("t");t.oninput=()=>document.title="CSChrome="+t.value;let n=0;addEventListener("wheel",e=>{n+=Math.sign(e.deltaY);document.title="CSChrome=wheel"+n})</script>`), 0o600)
		c := exec.Command(chrome, "--user-data-dir="+filepath.Join(dir, "u"), "--no-first-run", "--no-default-browser-check", "--window-position=700,150", "--window-size=700,500", "--app=file:///"+filepath.ToSlash(page))
		if err := c.Start(); err != nil {
			t.Skip(err)
		}
		defer func() { c.Process.Kill(); c.Wait(); time.Sleep(700 * time.Millisecond); os.RemoveAll(dir) }()
		var h win.HWND
		if !eventually(10*time.Second, func() bool {
			for _, w := range win.Windows() {
				if strings.HasPrefix(win.Title(w), "CSChrome=") {
					h = w
				}
			}
			return h != 0
		}) {
			t.Skip("Chrome did not open")
		}
		win.SetPos(h, ^win.HWND(0), 700, 150, 700, 500, 0x40)
		time.Sleep(time.Second)
		me.move(winA.point("Edit"))
		click(me)
		r.move(win.Point{X: 1000, Y: 450})
		click(r)
		time.Sleep(300 * time.Millisecond)
		winA.clear()
		const x, y = "THEQUICKBROWNFOXJUMPSOVERTHELAZYDOG", "0123456789012345678901234567890123"
		both(func() { typeText(me, x, 110*time.Millisecond) }, func() { typeText(r, y, 130*time.Millisecond) })
		if a, b := winA.text(), strings.TrimPrefix(win.Title(h), "CSChrome="); a != strings.ToLower(x) || b != y {
			t.Errorf("local  %q\nremote %q", a, b)
		}
		// The remote person scrolls while the local one keeps moving the mouse.
		// The real cursor has to stay with the local person.
		me.move(winA.point("Edit"))
		time.Sleep(50 * time.Millisecond)
		far := 0
		for i := range 60 {
			me.nudge(int32(2-i%2*4), 0)
			if i%6 == 0 {
				r.input(event{kind: evWheel, wheel: -120})
			}
			time.Sleep(8 * time.Millisecond)
			if win.CursorPos().X > 690 {
				far++
			}
		}
		if !eventually(time.Second, func() bool { return win.Title(h) == "CSChrome=wheel10" }) || far != 0 {
			t.Errorf("after 10 wheel steps the title is %q, cursor was away %d times", win.Title(h), far)
		}
	})
	t.Run("copy files to the other computer", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "za slanje.txt")
		os.WriteFile(p, []byte("abc"), 0o600)
		before := len(r.got(msgOffer))
		win.ClipOpen(0)
		win.ClipEmpty()
		win.ClipSet(win.CF_HDROP, win.DropFiles([]string{p}))
		win.ClipClose()
		if !eventually(2*time.Second, func() bool { return len(r.got(msgOffer)) > before }) {
			t.Fatal("no offer")
		}
		var o offer
		f := r.got(msgOffer)
		json.Unmarshal(f[len(f)-1].body, &o)
		if !slices.Equal(o.Names, []string{"za slanje.txt"}) || o.Bytes != 3 {
			t.Errorf("offer is %+v", o)
		}
	})
	t.Run("crossing the edge and coming back", func(t *testing.T) {
		me.move(win.Point{X: b.Right - 30, Y: b.Top + 400})
		time.Sleep(50 * time.Millisecond)
		// A swing that hits the edge and a small push must not cross.
		me.move(win.Point{X: b.Right - 1, Y: b.Top + 400})
		for range 3 {
			me.nudge(4, 0)
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		if len(r.got(msgEnter)) != 0 {
			t.Fatal("crossed without a real push")
		}
		for range 40 {
			me.nudge(12, 0)
			time.Sleep(5 * time.Millisecond)
		}
		if !eventually(time.Second, func() bool { return len(r.got(msgEnter)) == 1 }) {
			t.Fatal("did not cross")
		}
		if y := decodeY(r.got(msgEnter)[0].body); y < 0.3 || y > 0.45 {
			t.Errorf("crossed at height %.2f", y)
		}
		old := len(r.got(msgInput))
		for range 20 {
			me.nudge(10, 5)
			time.Sleep(5 * time.Millisecond)
		}
		typeText(me, "Q", 40*time.Millisecond)
		time.Sleep(100 * time.Millisecond)
		var dx, dy int32
		keys := 0
		for _, f := range r.got(msgInput)[old:] {
			e := decodeInput(f.body)
			dx, dy = dx+e.dx, dy+e.dy
			if e.kind == evKey && e.vk == 'Q' {
				keys++
			}
		}
		if dx < 100 || dy < 40 || keys != 2 {
			t.Errorf("other computer got dx=%d dy=%d keys=%d", dx, dy, keys)
		}
		r.l.input(frame{msgLeave, encodeY(0.5)})
		if !eventually(time.Second, func() bool { p := win.CursorPos(); return p.X == b.Right-3 && p.Y > 500 && p.Y < 580 }) {
			t.Errorf("cursor came back at %v", win.CursorPos())
		}
	})
	t.Run("remote person leaves over the edge", func(t *testing.T) {
		r.input(event{kind: evKey, vk: win.VKMarker}) // keeps the next two moves apart
		r.input(event{kind: evMove, dx: 5000})        // only reaches the edge
		r.input(event{kind: evKey, vk: win.VKMarker})
		r.input(event{kind: evMove, dx: 20})
		time.Sleep(100 * time.Millisecond)
		if len(r.got(msgLeave)) != 0 {
			t.Fatal("left without a real push")
		}
		r.input(event{kind: evMove, dx: 60})
		if !eventually(time.Second, func() bool { return len(r.got(msgLeave)) == 1 }) {
			t.Fatal("did not leave")
		}
		if n.arb.view().showRemote {
			t.Error("the coloured cursor is still visible")
		}
	})
	t.Run("lost connection releases keys", func(t *testing.T) {
		enter()
		r.move(winB.point("Edit"))
		click(r)
		r.key(0xA0, false)
		time.Sleep(200 * time.Millisecond)
		cancel()
		r.l.stop()
		if !eventually(2*time.Second, func() bool {
			n.arb.mu.Lock()
			defer n.arb.mu.Unlock()
			return !n.arb.present && len(n.arb.p[remote].live) == 0 && n.arb.p[remote].pending == 0
		}) {
			t.Error("Shift is still down")
		}
	})
	me.move(startPos)
	time.Sleep(50 * time.Millisecond)
}

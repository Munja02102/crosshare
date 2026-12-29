package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"crosshare/internal/win"
)

// dragSource is a window with the rights of an ordinary program whose whole
// surface can be dragged as the given file, like an icon in Explorer.
func dragSource(file string) {
	runtime.LockOSThread()
	win.OleInit()
	proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		if m == win.WM_LBUTTONDOWN {
			win.Drag(&win.DragData{Files: []string{file}}, func() bool { return true }, func(bool) {})
			return 0
		}
		return win.DefProc(h, m, w, l)
	})
	win.Class("CrosShareSource", proc)
	h := win.Create(8, "CrosShareSource", "CSSource", 0x00CF0000, 1000, 300, 400, 300, 0)
	win.Show(h, 4)
	time.AfterFunc(time.Minute, func() { os.Exit(0) })
	win.Loop()
}

func windowNamed(t *testing.T, ok func(title string) bool) (h win.HWND) {
	t.Helper()
	if !eventually(8*time.Second, func() bool {
		for _, w := range win.Windows() {
			if ok(win.Title(w)) {
				h = w
			}
		}
		return h != 0
	}) {
		t.Fatal("a window did not open")
	}
	return h
}

// TestDragDesktop drags files for real, in both directions. It moves the mouse.
// Run it with CROSSHARE_DESKTOP_TEST=1.
func TestDragDesktop(t *testing.T) {
	if os.Getenv("CROSSHARE_DESKTOP_TEST") == "" {
		t.Skip("set CROSSHARE_DESKTOP_TEST=1 to run")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := win.CursorPos()
	cfg := defaultConfig()
	cfg.Port, cfg.Key, cfg.bind = 23998, "desktop-test-key-123", "127.0.0.1"
	n, err := startNode(cfg, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.stop()
	r := &remotePerson{l: newTestLink(t, cfg.Key)}
	files := newTransfers(t.TempDir(), r.l.bulk)
	r.l.onFrame = func(f frame) {
		r.mu.Lock()
		r.frames = append(r.frames, f)
		r.mu.Unlock()
		switch f.typ {
		case msgFetch:
			files.frame(f)
		case msgRead:
			go files.serveRead(f.body)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer r.l.stop()
	go r.l.dial(ctx, "127.0.0.1:23998")
	if !eventually(5*time.Second, func() bool { return r.l.session() != nil && n.link.session() != nil }) || !n.drag.wait(dragHello, 5*time.Second) {
		t.Fatal("no connection or no helper")
	}
	me := localPerson{n.arb}
	b := win.VirtualScreen()
	defer func() {
		win.Send(buttonInput(0, false)) // whatever happens
		me.move(start)
	}()

	t.Run("a dragged file crosses the edge", func(t *testing.T) {
		src := filepath.Join(t.TempDir(), "preko ivice.txt")
		os.WriteFile(src, []byte("prevučeno"), 0o600)
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "CROSSHARE_TEST_SOURCE="+src)
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
		if shell, ok := win.ShellProcess(); ok && win.Elevated() {
			defer syscall.CloseHandle(shell)
			c.SysProcAttr.ParentProcess = shell
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { c.Process.Kill(); c.Wait() }()
		h := windowNamed(t, func(s string) bool { return s == "CSSource" })
		time.Sleep(200 * time.Millisecond)
		w := win.WindowRect(h)
		at := win.Point{X: (w.Left + w.Right) / 2, Y: (w.Top + w.Bottom) / 2}
		me.move(at)
		time.Sleep(50 * time.Millisecond)
		me.button(true)
		time.Sleep(100 * time.Millisecond)
		for x := at.X; x < b.Right-1; x += 40 {
			me.move(win.Point{X: min(x, b.Right-1), Y: at.Y})
			time.Sleep(8 * time.Millisecond)
		}
		for i := 0; i < 150 && len(r.got(msgEnter)) == 0; i++ {
			me.nudge(12, 0)
			time.Sleep(10 * time.Millisecond)
		}
		if len(r.got(msgEnter)) != 1 || !eventually(2*time.Second, func() bool { return len(r.got(msgOffer)) == 1 && len(r.got(msgDrag)) == 1 }) {
			t.Fatalf("crossings %d, drags %d, offers %d", len(r.got(msgEnter)), len(r.got(msgDrag)), len(r.got(msgOffer)))
		}
		var o offer
		json.Unmarshal(r.got(msgOffer)[0].body, &o)
		if !o.Drag || len(o.Tree) != 1 || o.Tree[0].Path != "preko ivice.txt" || o.ID != binary.BigEndian.Uint32(r.got(msgDrag)[0].body) {
			t.Errorf("offer is %+v", o)
		}
		me.nudge(30, 10)
		me.button(false)
		if !eventually(time.Second, func() bool {
			f := r.got(msgInput)
			if len(f) == 0 {
				return false
			}
			e := decodeInput(f[len(f)-1].body)
			return e.kind == evButton && e.button == 0 && !e.down
		}) {
			t.Error("letting go of the button did not reach the other computer")
		}
		if _, err := os.Stat(src); err != nil {
			t.Error("the original is gone")
		}
		if win.KeyIsDown(1) {
			t.Error("the button is still down here")
		}
		r.l.input(frame{msgLeave, encodeY(0.5)})
		eventually(time.Second, func() bool { n.arb.mu.Lock(); defer n.arb.mu.Unlock(); return !n.arb.away })
	})

	// A name of its own, or a window left over from a broken run would get the files.
	name := fmt.Sprintf("CSDrag%d", time.Now().UnixNano())
	dst := filepath.Join(t.TempDir(), name)
	os.Mkdir(dst, 0o700)
	exec.Command("explorer.exe", dst).Run()
	folder := windowNamed(t, func(s string) bool { return strings.HasSuffix(s, name) })
	defer func() { win.Post(folder, win.WM_CLOSE, 0, 0); time.Sleep(300 * time.Millisecond) }()
	win.SetPos(folder, ^win.HWND(0), 500, 150, 900, 600, 0x40)
	time.Sleep(700 * time.Millisecond)
	inside := win.Point{X: 950, Y: 600} // in the list of files, left of the preview

	// carry lets the remote person come over with a file in their hand.
	carry := func(name string, content []byte) uint32 {
		src := filepath.Join(t.TempDir(), name)
		os.WriteFile(src, content, 0o600)
		r.l.input(frame{msgEnter, encodeY(0.5)})
		r.pos = win.Point{X: b.Right - 1, Y: b.Top + int32(decodeY(encodeY(0.5))*float64(b.Bottom-b.Top))}
		id := files.newID()
		r.l.input(frame{msgDrag, tagged(id, nil)})
		files.announceDrag(id, []string{src})
		return id
	}
	walk := func(to win.Point) {
		from := r.pos
		for i := int32(1); i <= 20; i++ {
			r.move(win.Point{X: from.X + (to.X-from.X)*i/20, Y: from.Y + (to.Y-from.Y)*i/20})
			time.Sleep(10 * time.Millisecond)
		}
	}
	dragging := func() bool {
		n.arb.mu.Lock()
		defer n.arb.mu.Unlock()
		return n.arb.carry != nil && n.arb.carry.started
	}
	arrived := func(name string, content []byte) bool {
		var got []byte
		var err error
		ok := eventually(5*time.Second, func() bool {
			got, err = os.ReadFile(filepath.Join(dst, name))
			return err == nil && bytes.Equal(got, content)
		})
		if !ok {
			there, _ := filepath.Glob(filepath.Join(dst, "*"))
			t.Logf("%s: %d of %d bytes, %v; the folder has %q", name, len(got), len(content), err, there)
		}
		return ok
	}
	settled := func(t *testing.T) {
		t.Helper()
		if !eventually(3*time.Second, func() bool {
			n.arb.mu.Lock()
			defer n.arb.mu.Unlock()
			return n.arb.carry == nil && n.arb.p[remote].buttons == 0 && n.arb.p[remote].pending == 0
		}) || win.KeyIsDown(1) {
			t.Error("the drag did not end cleanly")
		}
	}

	t.Run("a small file is dropped into a folder", func(t *testing.T) {
		carry("mali.txt", []byte("mali"))
		if !eventually(3*time.Second, dragging) {
			t.Fatal("the drag did not start")
		}
		walk(inside)
		r.button(false)
		if !arrived("mali.txt", []byte("mali")) {
			t.Error("the file is not in the folder")
		}
		settled(t)
	})
	t.Run("a large file is read while it is copied", func(t *testing.T) {
		n.prefetch.Store(-1)
		defer n.prefetch.Store(100)
		big := bytes.Repeat([]byte("0123456789abcdef"), 2<<20)
		carry("veliki.bin", big)
		if !eventually(3*time.Second, dragging) {
			t.Fatal("the drag did not start")
		}
		walk(inside)
		start := time.Now()
		r.button(false)
		if !arrived("veliki.bin", big) {
			t.Error("the file is not in the folder")
		}
		t.Logf("32 MB in %v", time.Since(start).Round(time.Millisecond))
		settled(t)
	})
	t.Run("the button is let go before the file arrives", func(t *testing.T) {
		src := filepath.Join(t.TempDir(), "brzo.txt")
		os.WriteFile(src, []byte("brzo"), 0o600)
		id := files.newID()
		r.l.input(frame{msgDrag, tagged(id, nil)})
		walk(inside)
		r.button(false)
		time.Sleep(200 * time.Millisecond)
		files.announceDrag(id, []string{src})
		if !arrived("brzo.txt", []byte("brzo")) {
			t.Error("the file is not in the folder")
		}
		settled(t)
	})
	t.Run("Esc gives up", func(t *testing.T) {
		carry("ne.txt", []byte("ne"))
		if !eventually(3*time.Second, dragging) {
			t.Fatal("the drag did not start")
		}
		walk(inside)
		r.key(0x1B, false)
		r.key(0x1B, true)
		settled(t)
		r.button(false)
	})
	t.Run("going back over the edge gives up", func(t *testing.T) {
		carry("nazad.txt", []byte("nazad"))
		if !eventually(3*time.Second, dragging) {
			t.Fatal("the drag did not start")
		}
		walk(inside)
		walk(win.Point{X: b.Right - 1, Y: 500})
		before := len(r.got(msgLeave))
		for range 10 {
			r.input(event{kind: evMove, dx: 12})
			time.Sleep(10 * time.Millisecond)
		}
		if !eventually(time.Second, func() bool { return len(r.got(msgLeave)) > before }) {
			t.Error("the person could not go home")
		}
		settled(t)
	})
	time.Sleep(300 * time.Millisecond)
	for _, name := range []string{"ne.txt", "nazad.txt"} {
		if _, err := os.Stat(filepath.Join(dst, name)); err == nil {
			t.Errorf("%s was dropped although the person gave up", name)
		}
	}
}

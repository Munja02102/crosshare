package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crosshare/internal/win"
)

// The shortcuts of version 3.0 on the real desktop: the address of a page in
// Edge, a file chosen in Explorer, and pasting from the list of copied things.
// It opens windows of its own and types.
// Run it with CROSSHARE_DESKTOP_TEST=1.
func TestShortcutsDesktop(t *testing.T) {
	if os.Getenv("CROSSHARE_DESKTOP_TEST") == "" {
		t.Skip("set CROSSHARE_DESKTOP_TEST=1 to run")
	}
	saveClipboard(t)
	cfg := defaultConfig()
	cfg.Port, cfg.Key, cfg.Discover, cfg.bind = 23998, "desktop-test-key-123", false, "127.0.0.1"
	n, err := startNode(cfg, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer n.stop()
	if !n.drag.wait(dragHello, 10*time.Second) {
		t.Fatal("the helper did not start")
	}
	window := func(title string) (h win.HWND) {
		eventually(15*time.Second, func() bool {
			for _, w := range win.Windows() {
				if strings.Contains(win.Title(w), title) {
					h = w
				}
			}
			return h != 0
		})
		return h
	}

	t.Run("the page in Edge", func(t *testing.T) {
		title := fmt.Sprintf("CSStranica%d", time.Now().UnixNano())
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "<title>%s</title><input>", title) }))
		defer srv.Close()
		edge := filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)
		dir, err := os.MkdirTemp("", "cs-edge-")
		if err != nil {
			t.Fatal(err)
		}
		c := exec.Command(edge, "--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check", "--window-size=900,600", srv.URL+"/a/b?c=1")
		if err := c.Start(); err != nil {
			t.Skip("no Edge:", err)
		}
		defer func() {
			exec.Command("taskkill", "/PID", fmt.Sprint(c.Process.Pid), "/T", "/F").Run()
			c.Wait()
			time.Sleep(500 * time.Millisecond)
			os.RemoveAll(dir)
		}()
		h := window(title)
		if h == 0 {
			t.Fatal("the window did not open")
		}
		time.Sleep(time.Second)
		start := time.Now()
		s, ok := n.drag.look(h)
		t.Logf("asked for %v", time.Since(start).Round(time.Millisecond))
		if want := strings.TrimPrefix(srv.URL, "http://") + "/a/b?c=1"; !ok || s.Kind != "browser" || !strings.HasSuffix(s.Page, want) {
			t.Errorf("got %+v, %v, want %q", s, ok, want)
		}
	})

	t.Run("a file chosen in Explorer", func(t *testing.T) {
		name := fmt.Sprintf("CSFolder%d", time.Now().UnixNano())
		file := filepath.Join(t.TempDir(), name, "čitaj me.txt")
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte("x"), 0o644)
		if !win.Reveal(file) {
			t.Fatal("Explorer did not start")
		}
		h := window(name)
		if h == 0 {
			t.Fatal("the folder did not open")
		}
		defer win.Post(h, win.WM_CLOSE, 0, 0)
		var s sight
		if !eventually(5*time.Second, func() bool { s, _ = n.drag.look(h); return len(s.Files) == 1 }) || !strings.EqualFold(filepath.Base(s.Files[0]), "čitaj me.txt") {
			t.Errorf("chosen is %+v", s)
		}
	})

	t.Run("pasting from the list", func(t *testing.T) {
		w := openWindow(t, "CSTestA")
		me := localPerson{n.arb}
		list := startCopiedList(n.arb, &n.past, func(u user, id uint32) { n.reuse(id, func() { n.pasteFor(u) }) }, func() (string, [3]byte, [3]byte) { return "", [3]byte{}, [3]byte{} })
		n.list = list.toggle
		n.past.add(text("starije"), true)
		n.past.add(text("novije"), false)
		me.move(w.point("Edit"))
		click(me)
		time.Sleep(200 * time.Millisecond)
		w.clear()
		me.key(0xA2, false)
		me.key(0xA4, false)
		me.key('C', false)
		me.key('C', true)
		me.key(0xA4, true)
		me.key(0xA2, true)
		if !eventually(2*time.Second, list.open.Load) {
			t.Fatal("the list did not open")
		}
		me.key('2', false)
		me.key('2', true)
		if !eventually(3*time.Second, func() bool { return w.text() == "starije" }) {
			t.Errorf("the field holds %q", w.text())
		}
		if list.open.Load() {
			t.Error("the list is still open")
		}
	})
}

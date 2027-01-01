package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	osuser "os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crosshare/internal/win"
)

type settingsWindow struct {
	t           *testing.T
	base, token string
}

func (w settingsWindow) do(method, path, body string, change func(*http.Request)) (int, string) {
	w.t.Helper()
	r, _ := http.NewRequest(method, w.base+path, strings.NewReader(body))
	r.Header.Set("X-Token", w.token)
	if change != nil {
		change(r)
	}
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		w.t.Fatal(err)
	}
	defer a.Body.Close()
	b, _ := io.ReadAll(a.Body)
	return a.StatusCode, string(b)
}

func testSettings(t *testing.T) (s *settings, open func() settingsWindow, applied chan config, restarts chan bool) {
	c := defaultConfig()
	c.Key = "settings-test-key-123"
	applied, restarts = make(chan config, 5), make(chan bool, 5)
	s = &settings{auto: &fakeAutostart{}, pause: func(bool) {}, takeBack: func(uint32) {}, past: &history{on: true}, reuse: func(uint32) bool { return true }, update: &fakeUpdates{}, path: filepath.Join(t.TempDir(), "config.json"), cfg: c,
		live: func() live { return live{Connected: true} }, apply: func(c config) { applied <- c }, restart: func() { restarts <- true }}
	if err := c.write(s.path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s, func() settingsWindow {
		var w settingsWindow
		s.launch = func(url string) error {
			base, token, _ := strings.Cut(url, "/#")
			w = settingsWindow{t, base, token}
			return nil
		}
		if err := s.open("/"); err != nil {
			t.Fatal(err)
		}
		return w
	}, applied, restarts
}

func TestSettingsAreSavedAndApplied(t *testing.T) {
	s, open, applied, restarts := testSettings(t)
	w := open()
	if code, body := w.do("GET", "/state", "", nil); code != 200 || !strings.Contains(body, `"cursor_size":40`) {
		t.Fatal(code, body)
	}
	code, body := w.do("POST", "/save", `{"cursor_size":90,"cursor_color":"#00FF88","edge_push_px":0}`, nil)
	if code != 200 || !strings.Contains(body, `"restart":false`) {
		t.Fatal(code, body)
	}
	c := <-applied
	if c.CursorSize != 90 || c.CursorColor != "#00FF88" || c.EdgePush != 0 || c.Key != "settings-test-key-123" {
		t.Fatalf("applied %+v", c)
	}
	if again, err := readConfig(s.path); err != nil || again != c {
		t.Fatalf("the file holds %+v, %v", again, err)
	}
	if code, body = w.do("POST", "/save", `{"peer":" 192.168.1.7 "}`, nil); code != 200 || !strings.Contains(body, `"restart":true`) {
		t.Fatal(code, body)
	}
	select {
	case <-restarts:
	case <-time.After(3 * time.Second):
		t.Fatal("a new address needs a restart")
	}
	if again, _ := readConfig(s.path); again.Peer != "192.168.1.7" || again.CursorSize != 90 || len(applied) != 0 {
		t.Fatalf("the file holds %+v", again)
	}
}

func TestCopiedListInTheWindow(t *testing.T) {
	s, open, _, _ := testSettings(t)
	w := open()
	s.past.add(text("prvo"), true)
	s.past.add(text("Tajna#2026"), true)
	s.past.add(text(strings.Repeat("dugo ", 1000)), false)
	code, a := w.do("GET", "/copied", "", nil)
	if code != 200 || strings.Contains(a, "Tajna") || !strings.Contains(a, `"text":"prvo"`) || len(a) > 2000 {
		t.Fatal(code, a)
	}
	id := s.past.all()[1].id
	if code, _ := w.do("POST", "/copied", fmt.Sprintf(`{"forget":%d}`, id), nil); code != 200 || len(s.past.all()) != 1 {
		t.Error("not forgotten", code)
	}
	if code, _ := w.do("POST", "/copied", `{"clear":true}`, nil); code != 200 || len(s.past.all()) != 0 {
		t.Error("not cleared", code)
	}
	if code, _ := w.do("POST", "/copied", `{}`, nil); code != 400 {
		t.Error("an order about nothing", code)
	}
	if code, _ := w.do("GET", "/copied", "", func(r *http.Request) { r.Header.Del("X-Token") }); code != 403 {
		t.Error("strangers may read it", code)
	}
}

func TestSettingsWindowGivesOrders(t *testing.T) {
	s, open, _, _ := testSettings(t)
	var back []uint32
	s.takeBack = func(id uint32) { back = append(back, id) }
	w := open()
	if code, a := w.do("POST", "/window", `{"id":4000000000}`, nil); code != 200 || len(back) != 1 || back[0] != 4000000000 {
		t.Error(code, a, back)
	}
	for _, bad := range []string{`{}`, `{"id":-1}`, `x`} {
		if code, _ := w.do("POST", "/window", bad, nil); code != 400 || len(back) != 1 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, a := w.do("POST", "/search", "{}", nil); code != 400 || !strings.Contains(a, errNoRelease.Error()) {
		t.Error(code, a)
	}
	if code, _ := w.do("POST", "/pace", `{"slow":true}`, nil); code != 200 {
		t.Error("pace", code)
	}
	for _, p := range []string{"/window", "/search", "/pace"} {
		if code, _ := w.do("POST", p, `{"id":5}`, func(r *http.Request) { r.Header.Del("X-Token") }); code != 403 || len(back) != 1 {
			t.Errorf("%s works for strangers: %d", p, code)
		}
	}
}

func TestWrongSettingsAreRefused(t *testing.T) {
	s, open, applied, _ := testSettings(t)
	w := open()
	before, _ := os.ReadFile(s.path)
	for _, body := range []string{`{"cursor_size":5}`, `{"cursor_color":"red"}`, `{"key":"short"}`, `{"peer_side":"up"}`, `{"port":0}`, `{"prefetch_mb":-1}`,
		`{"peer":"http://a"}`, `{"name":"predugačko ime koje niko ne bi čitao"}`, `{"cursor_size":"big"}`, `nonsense`} {
		if code, a := w.do("POST", "/save", body, nil); code != 400 || !strings.Contains(a, `"error":"`) {
			t.Errorf("%s: %d %s", body, code, a)
		}
	}
	if after, _ := os.ReadFile(s.path); !bytes.Equal(before, after) || len(applied) != 0 {
		t.Error("wrong settings were saved")
	}
}

func TestSettingsAreOnlyForTheirWindow(t *testing.T) {
	_, open, _, _ := testSettings(t)
	w := open()
	for name, change := range map[string]func(*http.Request){
		"no token":       func(r *http.Request) { r.Header.Del("X-Token") },
		"wrong token":    func(r *http.Request) { r.Header.Set("X-Token", "x") },
		"another domain": func(r *http.Request) { r.Host = "evil.example" },
	} {
		for _, p := range [][2]string{{"GET", "/state"}, {"GET", "/alive"}, {"POST", "/save"}} {
			if code, body := w.do(p[0], p[1], "{}", change); code != 403 || strings.Contains(body, "key") {
				t.Errorf("%s got %d from %s", name, code, p[1])
			}
		}
	}
	if code, body := w.do("GET", "/", "", func(r *http.Request) { r.Header.Del("X-Token") }); code != 200 || strings.Contains(body, "settings-test-key") {
		t.Error("the page itself", code)
	}
	// A second window takes over from the first one.
	r, _ := http.NewRequest("GET", w.base+"/alive", nil)
	r.Header.Set("X-Token", w.token)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Body.Close()
	lines := bufio.NewReader(a.Body)
	if l, err := lines.ReadString('\n'); err != nil || !strings.HasPrefix(l, `{"connected":true`) {
		t.Fatal(l, err)
	}
	second := open()
	if _, err := lines.ReadString('\n'); err == nil {
		t.Error("the old window is still served")
	}
	if code, _ := second.do("GET", "/state", "", nil); code != 200 {
		t.Error("the new window got", code)
	}
}

func TestOldConfigGetsTheUsualSize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"peer":"10.0.0.2","port":23000,"peer_side":"left","key":"0123456789abcdef","cursor_color":"#ff5a1f","my_ghost_color":"#2f9bff","prefetch_mb":100}`), 0o600)
	if c, created, err := loadConfig(p); err != nil || created || c.CursorSize != 40 || c.EdgePush != 50 {
		t.Fatal(c, created, err)
	}
}

func TestCursorScales(t *testing.T) {
	for _, size := range []int{minCursorSize, arrowSize, maxCursorSize} {
		b := arrow([3]byte{255, 0, 0}, size)
		if len(b) != size*size*4 {
			t.Fatalf("size %d has %d bytes", size, len(b))
		}
		lowest := 0
		for i := 3; i < len(b); i += 4 {
			if b[i] != 0 {
				lowest = i / 4 / size
			}
		}
		if part := float64(lowest) / float64(size); part < .8 || part > .95 {
			t.Errorf("size %d is filled down to %.2f", size, part)
		}
	}
}

// The size chosen on one computer reaches the program on the other one.
func TestCursorSizeTravels(t *testing.T) {
	n := &node{over: &overlay{}}
	for sent, want := range map[string]int32{"\x00\x50": 80, "\xff\xff": maxCursorSize, "\x00\x00": minCursorSize, "\x01": minCursorSize, "\x00\x50\x07\x80\x04\x38Ana": 80} {
		if len(sent) < 2 {
			n.over.look.remoteSize = want // too short, must change nothing
		}
		n.frame(frame{msgLook, []byte(sent)})
		if got := n.over.look.remoteSize; got != want {
			t.Errorf("%q gave %d, not %d", sent, got, want)
		}
		if named := len(sent) > 6; named != (n.guest.Name == "Ana" && n.guest.Screen == win.Point{X: 1920, Y: 1080}) {
			t.Errorf("%q made the guest %+v", sent, n.guest)
		}
	}
}

// The cursor's window, hidden here, really changes its size.
func TestCursorWindowIsResized(t *testing.T) {
	o := startOverlay(newArbiter(true), [3]byte{255, 0, 0}, [3]byte{0, 0, 255})
	for _, size := range []int32{arrowSize, maxCursorSize, minCursorSize} {
		o.change(func(k *look) { k.remoteSize = size })
		var r win.Rect
		if !eventually(2*time.Second, func() bool {
			r = win.WindowRect(o.hwnd)
			return r.Right-r.Left == size && r.Bottom-r.Top == size
		}) {
			t.Fatalf("size %d gave the window %+v", size, r)
		}
	}
}

// After a restart the new copy waits until the old one has let go of the name.
func TestNewCopyWaitsForTheOldOne(t *testing.T) {
	name := fmt.Sprintf(`Local\CrosShareTest%d`, time.Now().UnixNano())
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "CROSSHARE_HOLD="+name)
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Process.Kill()
	out.Read(make([]byte, 1)) // it has the name
	if win.SingleInstance(name) || onlyInstance(name, false) {
		t.Fatal("two copies at once")
	}
	time.AfterFunc(300*time.Millisecond, func() { in.Close(); c.Wait() })
	if !onlyInstance(name, true) {
		t.Fatal("the name was never free")
	}
}

// hold is the other copy for the test above.
func hold(name string) {
	win.SingleInstance(name)
	os.Stdout.WriteString("x")
	io.Copy(io.Discard, os.Stdin)
}

// TestSettingsPreview serves the settings window with made-up values, to look at
// it without running the program. CROSSHARE_UI_PREVIEW=1 prints the address,
// CROSSHARE_UI_PREVIEW=window opens the real window, alone shows it without a connection,
// versions shows the list of versions, calm leaves out files and updates. It ends when the window is closed.
func TestSettingsPreview(t *testing.T) {
	how := os.Getenv("CROSSHARE_UI_PREVIEW")
	if how == "" {
		t.Skip("set CROSSHARE_UI_PREVIEW=1 to run")
	}
	s, _, applied, restarts := testSettings(t)
	page := "/"
	if how == "versions" {
		page = "/verzije"
	}
	for i, x := range []string{"https://www.rts.rs/vesti", "Milica, stižem u pet. Ponesi ključeve od podruma i onu crvenu fasciklu.", "Bulevar kralja Aleksandra 73, 11000 Beograd", "060/123-4567", "SELECT ime, grad FROM kupci WHERE grad = 'Niš'"} {
		s.past.add(text(x), i%2 == 0)
	}
	start := time.Now()
	var paused, loading atomic.Bool
	var began atomic.Int64
	s.pause = paused.Store
	s.update = &fakeUpdates{shown: previewVersions(), accepted: func() {
		loading.Store(true)
		began.Store(time.Now().UnixNano())
		time.AfterFunc(5*time.Second, func() { restarts <- true })
	}}
	s.live = func() live {
		// Two people who walk around, cross over, and send a file now and then.
		at := time.Since(start).Seconds()
		v := live{Connected: how != "alone", Delay: 1.8, Guest: "Milica", Files: []map[string]any{}}
		if !v.Connected {
			v.Guest = ""
		}
		v.Me = [2]float64{.5 + .4*math.Sin(at*.5), .5 + .3*math.Cos(at*.7)}
		v.Them = [2]float64{.5 + .4*math.Cos(at*.4), .5 + .35*math.Sin(at*.6)}
		v.Away, v.Present = v.Connected && int(at)/9%2 == 1, v.Connected && int(at)/13%2 == 1
		if v.Paused = paused.Load(); v.Paused {
			v.Away, v.Present = false, false
		}
		v.See = [2]bool{int(at)%7 == 5, int(at)%11 == 3}
		if v.Connected && how != "calm" {
			v.Windows = []shownWindow{{1, "Izveštaj za decembar - Word", true}, {2, "Nova kartica - Google Chrome", false}}
		}
		if v.Connected && at > 4 && how != "calm" {
			v.Update = updateState{State: "offer", From: fromNet, Version: previewVersions().Releases[0].Version}
			if loading.Load() {
				v.Update.State, v.Update.Part = "loading", min(time.Since(time.Unix(0, began.Load())).Seconds()/5, 1)
			}
		}
		if part := math.Mod(at, 14) / 9; v.Connected && part < 1.2 && how != "calm" {
			v.Files = append(v.Files, map[string]any{"id": 1, "out": int(at)/14%2 == 0, "name": "letovanje 2026.zip", "files": 1, "total": 840_000_000, "done": int(840e6 * min(part, 1))})
		}
		return v
	}
	var addr string
	s.launch = func(url string) error {
		addr = strings.TrimPrefix(url[:strings.Index(url[7:], "/")+7], "http://")
		if how == "window" {
			return openPage(url)
		}
		fmt.Println("PREVIEW", url)
		return nil
	}
	if err := s.open(page); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case c := <-applied:
			fmt.Printf("applied %+v\n", c)
		case <-restarts:
			fmt.Println("restart")
			s.close()
			return
		case <-time.After(time.Second):
			c, err := net.Dial("tcp", addr)
			if err != nil {
				return
			}
			c.Close()
		}
	}
}

// Where only an administrator may write, the settings go to the person's folder.
func TestConfigWithoutAdministrator(t *testing.T) {
	free, own := t.TempDir(), filepath.Join(t.TempDir(), "CrosShare")
	if got := configIn(free, own); got != filepath.Join(free, "config.json") {
		t.Error("beside the program it would be", got)
	}
	if left, _ := os.ReadDir(free); len(left) != 0 {
		t.Error("something was left behind", left)
	}
	if _, err := os.Stat(own); err == nil {
		t.Error("the other folder was made for nothing")
	}
	if win.Elevated() {
		t.Skip("an administrator may write everywhere")
	}
	locked := t.TempDir()
	c := defaultConfig()
	c.Key = "the-key-from-before"
	if err := c.write(filepath.Join(locked, "config.json")); err != nil {
		t.Fatal(err)
	}
	me, err := osuser.Current()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("icacls", locked, "/deny", "*"+me.Uid+":(WD,AD)").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	defer exec.Command("icacls", locked, "/remove:d", "*"+me.Uid).Run()
	for range 2 {
		got := configIn(locked, own)
		if got != filepath.Join(own, "config.json") {
			t.Fatal("in a locked folder it would be", got)
		}
		if c, err := readConfig(got); err != nil || c.Key != "the-key-from-before" {
			t.Error("the key was not brought along", err)
		}
	}
}

func TestOneCopyOnly(t *testing.T) {
	name := fmt.Sprintf(`Local\CrosShareTest%d`, os.Getpid())
	if !win.SingleInstance(name) {
		t.Fatal("it exists already")
	}
	if win.SingleInstance(name) {
		t.Error("two copies")
	}
}

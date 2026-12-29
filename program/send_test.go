package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"crosshare/internal/win"
)

func utf16le(s string) []byte {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return append(b, 0, 0)
}

func text(s string) []clipPart { return []clipPart{{partText, utf16le(s)}} }

func TestPasswordsAreNotKept(t *testing.T) {
	h := &history{on: true}
	for _, s := range []string{"Lozinka123", "xK9#mQ2$vL", "P@ssw0rd!", "moja_Tajna7", "ghp_16C7e42F292c6912E7710c838347Ae178B4a", "ABCDEFGHJKLMNPQRSTUV234567", "  Tajna2026!  ", "9f86d081884c7d659a2feaa0c55ad015"} {
		if h.add(text(s), true); len(h.list) != 0 {
			t.Errorf("%q was kept", s)
			h.forget(0)
		}
	}
	h.add(append(text("obična rečenica"), clipPart{kind: partSecret}), true)
	if len(h.list) != 0 {
		t.Error("something a password manager has marked was kept")
	}
	keep := []string{"Dobar dan, kako si?", "https://www.example.com/Strana?id=5&X=y", "ana.petrovic@example.com", "Izvestaj2026.docx", `C:\Users\Ana\Slika1.png`, "mleko", "060/123-4567", "12.500,00", "GetWindowText", "Žika i Pera 2", "www.rts.rs"}
	for _, s := range keep {
		h.add(text(s), true)
	}
	var got []string
	for _, c := range h.all() {
		got = append(got, c.text)
	}
	slices.Reverse(got)
	if !slices.Equal(got, keep) {
		t.Errorf("kept %q", got)
	}
}

func TestHistoryIsShortAndForgets(t *testing.T) {
	h := &history{}
	if h.add(text("rano"), true); len(h.list) != 0 {
		t.Error("kept although it is switched off")
	}
	h.allow(true)
	for i := range 30 {
		h.add(text("red "+string(rune('a'+i))), i%2 == 0)
	}
	if len(h.list) != historyMost {
		t.Fatal(len(h.list))
	}
	before := h.version()
	old := h.all()[5]
	h.add(text(old.text), false) // the same again goes to the top, and is not there twice
	if l := h.all(); len(l) != historyMost || l[0].text != old.text || l[0].mine || h.version() == before {
		t.Errorf("%+v", l[0])
	}
	if _, ok := h.get(old.id); ok {
		t.Error("the old entry is still there")
	}
	dib := make([]byte, 40+4*6)
	dib[0], dib[4], dib[8] = 40, 3, 2
	h.add([]clipPart{{partPicture, dib}}, true)
	if c := h.all()[0]; c.w != 3 || c.h != 2 || c.line() != "" {
		t.Errorf("a picture became %d x %d", c.w, c.h)
	}
	h.add([]clipPart{{partPicture, make([]byte, historyBytes)}, {partText, utf16le("veliko")}}, true)
	if len(h.list) != 0 && h.list[0].text == "veliko" {
		t.Error("something too large was kept")
	}
	h.add(text("a\r\n\t b   c"), true)
	if got := h.all()[0].line(); got != "a b c" {
		t.Errorf("%q", got)
	}
	if h.allow(false); len(h.list) != 0 {
		t.Error("switching it off does not empty it")
	}
}

func TestPageAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/Munja02102": "https://github.com/Munja02102", "https://a.rs/x?y=1#z": "https://a.rs/x?y=1#z", "http://stari.sajt.rs": "http://stari.sajt.rs",
		"192.168.1.1/admin": "http://192.168.1.1/admin", " rts.rs ": "https://rts.rs", "primer.rs:8080/a": "https://primer.rs:8080/a",
		"": "", "šta je novo": "", "vesti": "", "edge://settings": "", "about:blank": "", "chrome://flags": "", "file:///C:/a.html": "", "javascript:alert(1)": "",
		"localhost:3000": "", "127.0.0.1:8080/x": "", "http://localhost/": "", "https://": "", `a.rs" & calc`: "",
	} {
		got, err := pageAddress(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q became %q, %v", in, got, err)
		}
	}
}

func TestProgramsAreNotStarted(t *testing.T) {
	for _, p := range []string{"a.exe", "A.EXE", "slika.jpg.exe", "x.lnk", "x.ps1", "x.bat ", "x.exe.", "x.msi", "x.js"} {
		if !onlyShown(p) {
			t.Errorf("%q would be started", p)
		}
	}
	for _, p := range []string{"a.docx", "slika.png", "folder", "video.mp4", "a.exe.txt"} {
		if onlyShown(p) {
			t.Errorf("%q would not be opened", p)
		}
	}
}

func TestSentFilesAreKept(t *testing.T) {
	src, root := t.TempDir(), filepath.Join(t.TempDir(), "CrosShare")
	mk := func(name, what string) string {
		p := filepath.Join(src, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(what), 0o644)
		return p
	}
	a, err := keepFiles([]string{mk("izveštaj.docx", "prvi")}, root)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := keepFiles([]string{mk("izveštaj.docx", "drugi")}, root)
	if filepath.Base(a[0]) != "izveštaj.docx" || filepath.Base(b[0]) != "izveštaj (2).docx" || content(a[0]) != "prvi" || content(b[0]) != "drugi" {
		t.Errorf("%q and %q", a, b)
	}
	mk("folder/unutra/x.txt", "x")
	c, err := keepFiles([]string{filepath.Join(src, "folder")}, root)
	if err != nil || content(filepath.Join(c[0], "unutra", "x.txt")) != "x" {
		t.Error(c, err)
	}
	to := filepath.Join(root, "kopija")
	if err := copyAll(c[0], to); err != nil || content(filepath.Join(to, "unutra", "x.txt")) != "x" {
		t.Error("a folder on another disk", err)
	}
	if err := copyAll(a[0], to+".docx"); err != nil || content(to+".docx") != "prvi" {
		t.Error("a file on another disk", err)
	}
}

// Files sent to be opened travel as an offer, and are not lost when somebody
// copies something else at the same time.
func TestFilesToOpenAreOffered(t *testing.T) {
	from, to, offers := filePair(t)
	p := filepath.Join(t.TempDir(), "a.txt")
	os.WriteFile(p, []byte("zdravo"), 0o600)
	from.copied = 99
	from.announceOpen([]string{p})
	d, err := to.offered(<-offers)
	if err != nil || !d.Open || d.Drag {
		t.Fatal(d, err)
	}
	to.begin(d)
	<-d.done
	if d.err != nil || content(d.paths()[0]) != "zdravo" {
		t.Error(d.err)
	}
}

func TestShortcuts(t *testing.T) {
	a := newArbiter(true)
	did, far := make(chan uint16, 9), make(chan uint16, 9)
	a.hot = func(u user, vk uint16) { did <- vk }
	a.hotFar = func(vk uint16) { far <- vk }
	key := func(vk uint16, down bool) bool { return a.physicalKey(event{vk: vk, down: down}) }
	if key('S', true) || key('S', false) {
		t.Error("an ordinary S was taken")
	}
	key(0xA2, true)
	if key('C', true) || key('C', false) {
		t.Error("Ctrl+C was taken")
	}
	key(0xA4, true)
	if !key('S', true) || !key('S', true) || <-did != 'S' { // the second one is a repeat
		t.Error("Ctrl+Alt+S")
	}
	key(0xA2, false)
	if !key('S', false) || key('S', true) || key('S', false) {
		t.Error("the letter must be ours until it goes up, and not longer")
	}
	key(0xA2, true)
	if key('Q', true) || key('Q', false) {
		t.Error("another shortcut was taken")
	}
	var sent []event
	a.send = func(e event) { sent = append(sent, e) }
	a.away = true
	if !key('W', true) || <-far != 'W' || !key('W', false) || len(sent) != 0 {
		t.Error("the shortcut must go to the other computer as one, not as letters", sent)
	}
	time.Sleep(20 * time.Millisecond)
	if len(did) != 0 {
		t.Error("done twice")
	}
}

func TestListGetsKeysOfOnePerson(t *testing.T) {
	a := newArbiter(true)
	a.present = true
	a.p[remote].pos = win.Point{X: 300, Y: 300}
	var got []uint16
	clicks := make(chan win.Point, 5)
	c := &captor{u: remote, key: func(vk uint16) bool { got = append(got, vk); return vk == '3' }, click: func(p win.Point) { clicks <- p }}
	a.setCaptor(c)
	if a.physicalKey(event{vk: '3', down: true}) {
		t.Error("the other person's key was taken")
	}
	a.remoteInput(event{kind: evKey, vk: '3', down: true})
	a.remoteInput(event{kind: evKey, vk: '3'})
	a.remoteInput(event{kind: evKey, vk: 0xA0, down: true}) // Shift is never for the list
	a.remoteInput(event{kind: evKey, vk: 'X', down: true})
	if q := a.p[remote].queue; len(q) != 2 || q[1].vk != 'X' || !slices.Equal(got, []uint16{'3', 'X'}) {
		t.Errorf("the list got %v, the window %+v", got, q)
	}
	a.remoteInput(event{kind: evButton, down: true})
	if p := <-clicks; p != (win.Point{X: 300, Y: 300}) {
		t.Error("the click is at", p)
	}
	a.mu.Lock()
	a.dropRemote()
	a.mu.Unlock()
	if p := <-clicks; p != nowhere {
		t.Error("the list stays although its person has left")
	}
	a.setCaptor(nil)
}

// The helper looks at windows without disturbing them.
func TestHelperLooksIntoWindows(t *testing.T) {
	d := startDragger(func([]string) {}, func([]byte) {}, func() {})
	defer d.close()
	if !d.wait(dragHello, 5*time.Second) {
		t.Fatal("the helper did not start")
	}
	if s, ok := d.look(0); !ok || s.Kind != "" || len(s.Files) != 0 {
		t.Errorf("nothing looks like %+v, %v", s, ok)
	}
	if s, ok := d.look(win.Desktop()); !ok || s.Kind != "folder" {
		t.Errorf("the desktop looks like %q, %v", s.Kind, ok)
	}
}

func TestNamesOfFiles(t *testing.T) {
	if got := nameFiles([]string{`C:\a\Slika.png`}); got != "Slika.png" {
		t.Error(got)
	}
	if got := nameFiles([]string{"a", "b"}); got != "2 fajla" || strings.Contains(got, "KB") {
		t.Error(got)
	}
}

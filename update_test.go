package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// updatePair is two computers with programs made at different times. The first
// one is older.
func updatePair(t *testing.T) (older, newer *updater, restarted chan bool) {
	restarted = make(chan bool, 1)
	mk := func(build int64, content string) *updater {
		exe := filepath.Join(t.TempDir(), "crosshare.exe")
		os.WriteFile(exe, []byte(content), 0o755)
		u := newUpdater(exe, nil)
		u.mine.Build = build
		u.check = func(path string, want program) error {
			if b, err := os.ReadFile(path); err != nil || describeProgram(b).Sum != want.Sum {
				return errors.New("wrong file")
			}
			return nil
		}
		return u
	}
	older, newer = mk(1000, "MZ old"), mk(2000, "MZ new program")
	older.restart = func() { restarted <- true }
	newer.restart = func() { t.Error("the newer one restarted") }
	older.send = func(fs ...frame) error {
		for _, f := range fs {
			newer.frame(frame{f.typ, bytes.Clone(f.body)})
		}
		return nil
	}
	newer.send = func(fs ...frame) error {
		for _, f := range fs {
			older.frame(frame{f.typ, bytes.Clone(f.body)})
		}
		return nil
	}
	return older, newer, restarted
}

func content(p string) string { b, _ := os.ReadFile(p); return string(b) }

func TestOlderProgramIsReplaced(t *testing.T) {
	older, newer, restarted := updatePair(t)
	newer.mine.Version, newer.mine.Notes = "9.9", append([]release{{Version: "9.9", Title: "Nova"}}, newer.mine.Notes...)
	var offers []string
	older.offered = func(v string) { offers = append(offers, v) }
	if older.accept() == nil {
		t.Error("something was accepted before it was offered")
	}
	older.connected()
	newer.connected()
	newer.connected() // the same again must not disturb the person again
	if older.state().State != "offer" || older.state().Version != "9.9" || newer.state().State != "older" || !slices.Equal(offers, []string{"9.9"}) {
		t.Fatalf("states %+v and %+v, offers %q", older.state(), newer.state(), offers)
	}
	v := older.versions()
	if len(v.Releases) < 3 || v.Releases[0].State != "new" || v.Releases[0].Title != "Nova" || v.Releases[1].State != "mine" || v.Releases[2].State != "old" || v.Theirs != "9.9" || v.Previous != "" {
		t.Errorf("shown %+v", v)
	}
	if newer.accept() == nil {
		t.Error("the newer program would take the older one")
	}
	if err := older.accept(); err != nil {
		t.Fatal(err)
	}
	waitRestart(t, older, restarted)
	if content(older.exe) != "MZ new program" || content(older.exe+".old") != "MZ old" || content(newer.exe) != "MZ new program" {
		t.Error("wrong files")
	}
	if _, err := os.Stat(older.exe + ".new"); err == nil {
		t.Error("the downloaded file is still there")
	}
	older.disconnected()
	if older.state().State != "" || offers[len(offers)-1] != "" {
		t.Error("the offer outlives the connection")
	}
	if err := undoUpdate(older.exe); err != nil || content(older.exe) != "MZ old" {
		t.Error("the old program did not come back", err)
	}
	if _, err := older.previous(); err == nil {
		t.Error("there is no previous program any more")
	}
}

func waitRestart(t *testing.T, u *updater, restarted chan bool) {
	t.Helper()
	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("no restart", u.state())
	}
}

// A finished version lies in the folder next to the program.
func TestVersionFromTheFolder(t *testing.T) {
	u, newer, restarted := updatePair(t)
	var offers []string
	u.offered = func(v string) { offers = append(offers, v) }
	folder := filepath.Join(filepath.Dir(u.exe), folderName)
	os.Mkdir(folder, 0o755)
	image := []byte("MZ from the folder")
	p := describeProgram(image)
	p.Build, p.Version = 3000, "3.0"
	note, _ := json.Marshal(p)
	os.WriteFile(filepath.Join(folder, newProgram), image, 0o755)
	u.look()
	if u.tell(); u.state().State != "" || len(offers) != 0 {
		t.Fatal("offered before the note was there")
	}
	os.WriteFile(filepath.Join(folder, folderNotes), note, 0o644)
	newer.connected() // also newer, but not as new
	u.look()
	u.tell()
	u.look()
	u.tell()
	if s := u.state(); s.State != "offer" || s.From != fromFolder || s.Version != "3.0" || !slices.Equal(offers, []string{newer.mine.name(), "3.0"}) {
		t.Fatalf("state %+v, offers %q", s, offers)
	}
	u.disconnected()
	if s := u.state(); s.State != "offer" {
		t.Error("the folder does not need a connection")
	}
	if err := u.accept(); err != nil {
		t.Fatal(err)
	}
	waitRestart(t, u, restarted)
	if content(u.exe) != "MZ from the folder" {
		t.Error("wrong program", content(u.exe))
	}

	// The new program goes back to the one before it, and forth again.
	v := &updater{exe: u.exe, mine: p, check: u.check, offered: func(string) {}, restart: u.restart}
	if got := v.versions().Previous; got != u.mine.name() {
		t.Errorf("previous is %q", got)
	}
	if err := v.goBack(); err != nil {
		t.Fatal(err)
	}
	waitRestart(t, v, restarted)
	if content(u.exe) != "MZ old" || content(u.exe+".old") != "MZ from the folder" {
		t.Error("going back left the wrong files")
	}
	if got, err := u.previous(); err != nil || got.Version != "3.0" {
		t.Error("no way forward", got, err)
	}
	os.WriteFile(u.exe+".old", []byte("MZ from the f0lder"), 0o755)
	if u.goBack() == nil {
		t.Error("a damaged program was brought back")
	}
	os.Remove(filepath.Join(folder, folderNotes))
	if u.look(); u.state().State != "" {
		t.Error("the folder is empty but something is offered")
	}
}

func TestListOfVersions(t *testing.T) {
	p, err := thisProgram(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	last := [2]int{1 << 30, 0}
	for _, r := range p.Notes {
		var v [2]int
		if n, _ := fmt.Sscanf(r.Version, "%d.%d", &v[0], &v[1]); n != 2 || v[0] > last[0] || v[0] == last[0] && v[1] >= last[1] {
			t.Errorf("version %q is out of order", r.Version)
		}
		last = v
		if !strings.HasPrefix(r.Art, "<svg ") || strings.Contains(r.Art, "<script") || !slices.Contains([]string{"me", "guest", "black"}, r.Paint) {
			t.Errorf("version %s has no good picture", r.Version)
		}
		if r.Title == "" || r.Date == "" || len(r.Items) == 0 {
			t.Errorf("version %s says nothing", r.Version)
		}
		for _, i := range r.Items {
			if !slices.Contains([]string{"novo", "bolje", "popravljeno"}, i.Kind) || i.Text == "" {
				t.Errorf("version %s has a strange line %+v", r.Version, i)
			}
		}
	}
	if b, _ := json.Marshal(p); len(b) > 200_000 {
		t.Error("the list is too long to be sent at every connection")
	}
}

// fakeUpdates stands in for the updater in the tests of the windows.
type fakeUpdates struct {
	shown    versions
	accepted func()
	back     int
}

func (f *fakeUpdates) accept() error {
	if f.accepted == nil {
		return errors.New("nema")
	}
	f.accepted()
	return nil
}
func (f *fakeUpdates) goBack() error           { f.back++; return nil }
func (f *fakeUpdates) versions() versions      { return f.shown }
func (f *fakeUpdates) search() (string, error) { return "", errNoRelease }

func previewVersions() versions {
	u := &updater{exe: "x"}
	all, _ := thisProgram(os.Args[0])
	u.mine.Notes, u.mine.Arch = all.Notes[1:], all.Arch
	u.mine.Build, u.mine.Version = 1_798_451_040, u.mine.Notes[0].Version
	u.theirs = all
	u.theirs.Build = u.mine.Build + 9000
	v := u.versions()
	v.Previous = all.Notes[2].Version
	return v
}

func TestGoingBackStopsAutomaticUpdates(t *testing.T) {
	s, open, applied, _ := testSettings(t)
	up := s.update.(*fakeUpdates)
	w := open()
	if code, a := w.do("POST", "/save", `{"auto_update":true}`, nil); code != 200 || !(<-applied).AutoUpdate {
		t.Fatal(code, a)
	}
	if _, a := w.do("GET", "/versions", "", nil); !strings.Contains(a, `"auto":true`) {
		t.Error(a)
	}
	if code, a := w.do("POST", "/previous", "{}", nil); code != 200 || up.back != 1 || (<-applied).AutoUpdate {
		t.Error(code, a)
	}
	if code, _ := w.do("POST", "/update", "{}", nil); code != 400 {
		t.Error("nothing to update to, yet", code)
	}
	if code, a := w.do("GET", "/verzije", "", func(r *http.Request) { r.Header.Del("X-Token") }); code != 200 || !strings.Contains(a, "Tvoja verzija") {
		t.Error("the page", code)
	}
}

func TestBadProgramIsRefused(t *testing.T) {
	for name, spoil := range map[string]func(older, newer *updater){
		"broken on the way": func(older, newer *updater) {
			newer.send = func(fs ...frame) error {
				if fs[0].typ == msgProgram {
					fs[0].body[5] ^= 1
				}
				older.frame(fs[0])
				return nil
			}
		},
		"changed on disk": func(_, newer *updater) { os.WriteFile(newer.exe, []byte("MZ something else"), 0o755) },
		"does not run":    func(older, _ *updater) { older.check = func(string, program) error { return errors.New("ne radi") } },
	} {
		older, newer, restarted := updatePair(t)
		newer.connected()
		spoil(older, newer)
		older.accept()
		if !eventually(3*time.Second, func() bool { return older.state().Failed != "" }) || len(restarted) != 0 {
			t.Errorf("%s: %+v", name, older.state())
		}
		if content(older.exe) != "MZ old" || older.state().State != "offer" {
			t.Errorf("%s: the old program holds %q, state %+v", name, content(older.exe), older.state())
		}
	}
	older, newer, restarted := updatePair(t)
	newer.connected()
	older.frame(frame{msgProgram, []byte("MZ new program")}) // nobody asked for it
	time.Sleep(50 * time.Millisecond)
	if content(older.exe) != "MZ old" || len(restarted) != 0 {
		t.Error("a program that was not asked for was installed")
	}
	older.mine.Build = 0
	newer.connected()
	if older.state().State != "" {
		t.Error("an unfinished program must not be replaced")
	}
}

// Even programs that cannot work together can exchange the program.
func TestDifferentProtocolsExchangeOnlyTheProgram(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := newTestLink(t, "correct-key-correct-key"), newTestLink(t, "correct-key-correct-key")
	a.protocol = protocolVersion + 1
	odd := make(chan bool, 4)
	got := make(chan frame, 10)
	for _, l := range []*link{a, b} {
		l.onUp = func(bool) { t.Error("they must not work together") }
		l.onDown = func() { t.Error("down without up") }
		l.onOdd = func(on bool) { odd <- on }
	}
	b.onFrame = func(f frame) { got <- f }
	go a.dial(ctx, listenOn(t, b))
	if !<-odd || !<-odd || a.session() != nil || b.session() != nil {
		t.Fatal("no limited connection")
	}
	s := a.anySession()
	s.bulk.write(frame{msgClip, []byte("x")}, frame{msgVersion, []byte("v")})
	s.ctrl.post(frame{msgEnter, encodeY(0.5)})
	if f := <-got; f.typ != msgVersion || string(f.body) != "v" {
		t.Errorf("got %d %q", f.typ, f.body)
	}
	if err := b.program(frame{typ: msgProgramAsk}); err != nil {
		t.Error(err)
	}
	cancel()
	a.anySession().close()
	if <-odd || <-odd {
		t.Error("the end was not reported")
	}
	if len(got) != 0 {
		t.Error("another message got through")
	}
}

func TestPauseKeepsPeopleAtHome(t *testing.T) {
	a, _ := carrying(t) // the remote person is here, with files in their hand
	left, recalled := 0, 0
	a.leave, a.recall = func(float64) { left++ }, func() { recalled++ }
	a.connected = true
	a.setPaused(true)
	if a.present || left != 1 || a.carry != nil || a.open() {
		t.Error("the remote person is still here")
	}
	a.remoteEnter(.5)
	if a.present || left != 2 {
		t.Error("somebody came in during the pause")
	}
	a.setPaused(false)
	a.remoteEnter(.5)
	if !a.present || !a.open() {
		t.Error("nobody can come in after the pause")
	}
	a.farPaused = true
	if a.open() {
		t.Error("the other person's pause does not count")
	}
	a.away = true
	a.setPaused(true)
	if recalled != 1 {
		t.Error("the local person was not called home")
	}
	a.setConnected(true)
	if a.farPaused {
		t.Error("a new connection starts without their pause")
	}
}

func TestPauseTravels(t *testing.T) {
	a, _ := carrying(t)
	n := &node{arb: a, link: &link{}}
	n.frame(frame{msgPause, []byte{1}})
	if !a.farPaused {
		t.Error("the pause did not arrive")
	}
	n.frame(frame{msgPause, nil})
	n.frame(frame{msgPause, []byte{0}})
	if a.farPaused {
		t.Error("the pause did not end")
	}
	n.setPaused(true)
	if !a.paused || !n.paused.Load() {
		t.Error("not paused")
	}
}

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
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
	var offers []string
	older.offered = func(v string) { offers = append(offers, v) }
	if older.accept() == nil {
		t.Error("something was accepted before it was offered")
	}
	older.connected()
	newer.connected()
	if older.state().State != "offer" || newer.state().State != "older" || len(offers) != 1 {
		t.Fatalf("states %+v and %+v, offers %q", older.state(), newer.state(), offers)
	}
	if newer.accept() == nil {
		t.Error("the newer program would take the older one")
	}
	if err := older.accept(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("no restart", older.state())
	}
	if content(older.exe) != "MZ new program" || content(older.exe+".old") != "MZ old" || content(newer.exe) != "MZ new program" {
		t.Error("wrong files")
	}
	if _, err := os.Stat(older.exe + ".new"); err == nil {
		t.Error("the downloaded file is still there")
	}
	if err := undoUpdate(older.exe); err != nil || content(older.exe) != "MZ old" {
		t.Error("the old program did not come back", err)
	}
	older.disconnected()
	if older.state().State != "" || offers[len(offers)-1] != "" {
		t.Error("the offer outlives the connection")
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

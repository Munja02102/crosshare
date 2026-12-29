package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"crosshare/internal/win"
)

func TestCrashesAreSeen(t *testing.T) {
	for lives, want := range map[string]bool{"100 2": true, "100 0": false, "5000 2": false} {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "CROSSHARE_LIVES="+lives)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if got := win.Crashes(c.Process.Pid, 2*time.Second); got != want {
			t.Errorf("%q: crashed is %v", lives, got)
		}
		c.Process.Kill()
		c.Wait()
	}
	if win.Crashes(0, time.Second) {
		t.Error("nobody can crash")
	}
}

// A version that crashes is taken away and does not come back by itself.
func TestCrashedVersionIsTakenAway(t *testing.T) {
	older, newer, restarted := updatePair(t)
	newer.connected()
	if err := older.accept(); err != nil {
		t.Fatal(err)
	}
	waitRestart(t, older, restarted)
	if older.took.Build != 2000 {
		t.Fatalf("it remembers %+v", older.took)
	}
	if err := putBack(older.exe, older.took); err != nil || content(older.exe) != "MZ old" {
		t.Fatal("the old program is not back", err, content(older.exe))
	}

	again := newUpdater(older.exe, older.send)
	again.mine.Build, again.check = 1000, older.check
	again.restart = func() { restarted <- true }
	var offers []string
	again.ready(func(v string) { offers = append(offers, v) }, again.restart)
	newer.send = func(fs ...frame) error {
		for _, f := range fs {
			again.frame(f)
		}
		return nil
	}
	newer.connected()
	if s := again.state(); s.State != "offer" || s.Failed == "" || len(offers) != 0 {
		t.Errorf("state %+v, offers %q", s, offers) // Failed keeps it from being taken automatically
	}
	// The person may still insist, and then it counts as new again.
	if err := again.accept(); err != nil {
		t.Fatal(err)
	}
	waitRestart(t, again, restarted)
	if _, err := os.Stat(older.exe + crashNote); err == nil {
		t.Error("the note about the crash is still there")
	}
}

func TestNothingToPutBack(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "crosshare.exe")
	os.WriteFile(exe, []byte("MZ"), 0o755)
	if putBack(exe, program{Build: 5}) == nil {
		t.Error("there was no old program")
	}
	if content(exe) != "MZ" {
		t.Error("the only program is gone")
	}
}

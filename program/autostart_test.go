package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crosshare/internal/win"
)

type fakeAutostart struct{ on, broken bool }

func (f *fakeAutostart) enabled() bool { return f.on }
func (f *fakeAutostart) set(on bool) error {
	if f.broken {
		return errors.New("ne može")
	}
	f.on = on
	return nil
}

func TestAutostartSwitch(t *testing.T) {
	s, open, _, _ := testSettings(t)
	w := open()
	for body, want := range map[string]string{`{"on":true}`: `{"autostart":true}`, `{"on":false}`: `{"autostart":false}`} {
		if code, a := w.do("POST", "/autostart", body, nil); code != 200 || strings.TrimSpace(a) != want {
			t.Error(body, code, a)
		}
	}
	s.auto.(*fakeAutostart).broken = true
	for _, body := range []string{`{"on":true}`, `{}`, `x`} {
		if code, a := w.do("POST", "/autostart", body, nil); code != 400 || !strings.Contains(a, `"error"`) {
			t.Error(body, code, a)
		}
	}
}

// TestAutostartWithoutAdministrator uses the real Run key, under another name.
func TestAutostartWithoutAdministrator(t *testing.T) {
	if win.Elevated() {
		t.Skip("an administrator gets a task instead")
	}
	a := &autostart{task: fmt.Sprintf("CrosShareTestRun%d", os.Getpid()), exe: `C:\Šta & kako\crosshare.exe`, args: `-config "C:\Šta & kako\config.json"`}
	defer win.DeleteUserValue(runKey, a.task)
	defer win.DeleteUserValue(approvedKey, a.task)
	if a.enabled() {
		t.Fatal("it exists already")
	}
	for range 2 {
		if err := a.set(true); err != nil || !a.enabled() {
			t.Fatal("not switched on", err)
		}
	}
	if got, want := win.UserText(runKey, a.task), `"C:\Šta & kako\crosshare.exe" -config "C:\Šta & kako\config.json"`; got != want {
		t.Errorf("Windows would run %s, not %s", got, want)
	}
	if (&autostart{task: a.task, exe: `C:\other.exe`, args: a.args}).enabled() {
		t.Error("another program counts as this one")
	}
	// The person switches it off in Task Manager, and later on again here.
	if err := win.SetUserText(approvedKey, a.task, "\u0003"); err != nil {
		t.Fatal(err)
	}
	if a.enabled() {
		t.Error("switched off in Task Manager, but shown as on")
	}
	if err := a.set(true); err != nil || !a.enabled() {
		t.Error("it cannot be switched on again", err)
	}
	for range 2 {
		if err := a.set(false); err != nil || a.enabled() {
			t.Error("it is still on", err)
		}
	}
}

// TestAutostartTask makes a real task under another name, lets Windows run it
// once to see that it gets the rights of an administrator, and deletes it.
func TestAutostartTask(t *testing.T) {
	if !win.Elevated() {
		t.Skip("needs an administrator")
	}
	out := filepath.Join(t.TempDir(), "šta & kako.txt")
	a := &autostart{
		task: fmt.Sprintf("CrosShareTest%d", os.Getpid()),
		exe:  filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"),
		args: `/c whoami /groups > "` + out + `"`,
	}
	if a.enabled() {
		t.Fatal("it exists already")
	}
	defer a.set(false)
	for range 2 { // again, over the old one
		if err := a.set(true); err != nil {
			t.Fatal(err)
		}
	}
	if !a.enabled() {
		t.Error("the task is not recognised")
	}
	if (&autostart{task: a.task, exe: `C:\other.exe`, args: a.args}).enabled() {
		t.Error("another program counts as this one")
	}
	if err := schtasks("/run", "/tn", a.task); err != nil {
		t.Fatal(err)
	}
	if !eventually(10*time.Second, func() bool { b, _ := os.ReadFile(out); return bytes.Contains(b, []byte("S-1-16-12288")) }) {
		b, _ := os.ReadFile(out)
		t.Errorf("the task did not run as administrator: %.200s", b)
	}
	if err := a.set(false); err != nil || a.enabled() {
		t.Error("the task is still there", err)
	}
	if err := a.set(false); err != nil {
		t.Error("switching off twice", err)
	}
}

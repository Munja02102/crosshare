package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"crosshare/internal/win"
)

// A new version may start and crash a moment later. Then nobody would be left to
// repair it, and versions come from GitHub by themselves. So the old program,
// whose file still lies next to the new one, stays for a minute as a guard. If
// the new one crashes meanwhile, the guard puts itself back in its place.

const guardFor = time.Minute

// startGuard runs in the old program, right after it has started the new one.
func startGuard(exe, config string, pid int, took program) error {
	b, _ := json.Marshal(took)
	c := exec.Command(exe+".old", "-guard", strconv.Itoa(pid), "-took", string(b), "-config", config)
	return c.Start()
}

// runGuard is the guard's process.
func runGuard(pid int, took, config string) {
	self, err := os.Executable()
	if err != nil || !win.Crashes(pid, guardFor) {
		return
	}
	exe := strings.TrimSuffix(self, ".old")
	var bad program
	json.Unmarshal([]byte(took), &bad)
	// What it said when it crashed would be overwritten by the next start.
	if b, err := os.ReadFile(crashFile()); err == nil && len(b) > 0 {
		os.WriteFile(filepath.Join(os.TempDir(), "CrosShare-crash-"+strconv.FormatInt(bad.Build, 10)+".txt"), b, 0o600)
	}
	if putBack(exe, bad) == nil {
		exec.Command(exe, "-restarted", "-news", "-config", config).Start()
	}
}

func crashFile() string { return filepath.Join(os.TempDir(), "CrosShare-crash.txt") }

// putBack brings the previous program back and notes which one was no good, so
// that it is not taken again by itself.
func putBack(exe string, bad program) (err error) {
	if _, err = os.Stat(exe + ".old"); err != nil {
		return err // better a program that crashes than none
	}
	// The helpers of the crashed program end a moment after it, and until then
	// Windows does not let its file go.
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if err = os.Remove(exe); err == nil || os.IsNotExist(err) {
			break
		}
	}
	if err = undoUpdate(exe); err != nil {
		return err
	}
	b, _ := json.Marshal(bad)
	return os.WriteFile(exe+crashNote, b, 0o600)
}

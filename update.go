package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Keeping both computers on the same version. When they connect, each says when
// its program was made. The one with the older program asks its person, and
// after a yes it gets the newer program from the other computer.
//
// The program is trusted because the connection is: whoever has the key can
// control this computer anyway.

// build is set with -ldflags "-X main.build=…" only to try updates out.
// Otherwise the time of the git commit counts.
var build string

// program describes a copy of the program. The format must stay readable for
// every later version.
type program struct {
	Build int64 // Unix time; 0 for a program made from unsaved changes
	Size  int64
	Sum   string // SHA-256
	Arch  string
}

func buildTime() int64 {
	if build != "" {
		n, _ := strconv.ParseInt(build, 10, 64)
		return n
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return 0
	}
	var at time.Time
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.time":
			at, _ = time.Parse(time.RFC3339, s.Value)
		case "vcs.modified":
			if s.Value != "false" {
				return 0
			}
		}
	}
	if at.IsZero() {
		return 0
	}
	return at.Unix()
}

func (p program) version() string {
	if p.Build == 0 {
		return "probna"
	}
	return time.Unix(p.Build, 0).Format("2.1.2006. 15:04")
}

func describeProgram(image []byte) program {
	sum := sha256.Sum256(image)
	return program{Size: int64(len(image)), Sum: hex.EncodeToString(sum[:]), Arch: runtime.GOARCH}
}

const updateLimit = 2 * time.Minute

type updater struct {
	exe     string
	send    func(...frame) error
	check   func(path string, want program) error // tries a new program out
	offered func(version string)                  // the other computer has a newer program; empty when it has gone
	restart func()                                // starts the new program

	mu     sync.Mutex
	mine   program
	theirs program
	asked  time.Time // when their program was asked for
	failed string
}

func newUpdater(exe string, send func(...frame) error) *updater {
	u := &updater{exe: exe, send: send, check: tryProgram, offered: func(string) {}, restart: func() {}}
	if image, err := os.ReadFile(exe); err == nil {
		u.mine = describeProgram(image)
		u.mine.Build = buildTime()
	}
	return u
}

// ready connects the updater with the rest of the program, which starts later.
func (u *updater) ready(offered func(version string), restart func()) {
	u.mu.Lock()
	u.offered, u.restart = offered, restart
	version := ""
	if u.newer() {
		version = u.theirs.version()
	}
	u.mu.Unlock()
	if version != "" {
		offered(version)
	}
}

// connected tells the other computer about this program.
func (u *updater) connected() {
	u.mu.Lock()
	b, _ := json.Marshal(u.mine)
	u.mu.Unlock()
	u.send(frame{msgVersion, b})
}

func (u *updater) disconnected() {
	u.mu.Lock()
	u.theirs, u.asked = program{}, time.Time{}
	offered := u.offered
	u.mu.Unlock()
	offered("")
}

// newer reports whether the other computer's program should replace this one.
// The caller holds mu.
func (u *updater) newer() bool {
	return u.mine.Build != 0 && u.theirs.Build > u.mine.Build && u.theirs.Arch == u.mine.Arch
}

// updateState is what the settings window shows.
type updateState struct {
	State   string `json:"state"` // "", offer, loading, older
	Version string `json:"version"`
	Failed  string `json:"failed"`
}

func (u *updater) state() updateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := updateState{Version: u.theirs.version(), Failed: u.failed}
	switch {
	case u.newer() && time.Since(u.asked) < updateLimit:
		s.State = "loading"
	case u.newer():
		s.State = "offer"
	case u.theirs.Build != 0 && u.theirs.Build < u.mine.Build:
		s.State = "older"
	}
	return s
}

// accept asks for the newer program.
func (u *updater) accept() error {
	u.mu.Lock()
	if !u.newer() {
		u.mu.Unlock()
		return errors.New("drugi računar nema noviju verziju")
	}
	if time.Since(u.asked) < updateLimit {
		u.mu.Unlock()
		return nil
	}
	u.asked, u.failed = time.Now(), ""
	u.mu.Unlock()
	log.Print("preuzimam noviju verziju programa")
	if err := u.send(frame{typ: msgProgramAsk}); err != nil {
		u.fail(err)
		return err
	}
	return nil
}

func (u *updater) fail(err error) {
	log.Printf("ažuriranje nije uspelo: %v", err)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.asked, u.failed = time.Time{}, err.Error()
}

func (u *updater) frame(f frame) {
	switch f.typ {
	case msgVersion:
		var p program
		if json.Unmarshal(f.body, &p) != nil {
			return
		}
		u.mu.Lock()
		u.theirs, u.failed = p, ""
		offer, offered := u.newer(), u.offered
		u.mu.Unlock()
		if offer {
			log.Printf("drugi računar ima noviju verziju programa (%s)", p.version())
			offered(p.version())
		}
	case msgProgramAsk:
		go u.give()
	case msgProgram:
		u.mu.Lock()
		want, wanted := u.theirs, u.newer() && !u.asked.IsZero()
		u.mu.Unlock()
		if wanted {
			go u.take(f.body, want)
		}
	}
}

// give sends this program to the other computer.
func (u *updater) give() {
	u.mu.Lock()
	mine := u.mine
	u.mu.Unlock()
	image, err := os.ReadFile(u.exe)
	if got := describeProgram(image); err != nil || mine.Build == 0 || got.Sum != mine.Sum {
		log.Print("program se promenio otkad je pokrenut, pa ne mogu da ga pošaljem")
		image = nil
	}
	u.send(frame{msgProgram, image})
	if image != nil {
		log.Print("nova verzija je poslata drugom računaru")
	}
}

// take puts the received program in place of this one.
func (u *updater) take(image []byte, want program) {
	got := describeProgram(image)
	if got.Size != want.Size || got.Sum != want.Sum || !bytes.HasPrefix(image, []byte("MZ")) {
		u.fail(errors.New("program nije stigao ceo"))
		return
	}
	if err := u.install(image, want); err != nil {
		u.fail(err)
		return
	}
	log.Printf("program je ažuriran na verziju %s, ponovo ga pokrećem", want.version())
	u.mu.Lock()
	restart := u.restart
	u.mu.Unlock()
	restart()
}

// Windows does not let a running program be overwritten, but it can be renamed.
func (u *updater) install(image []byte, want program) error {
	fresh, old := u.exe+".new", u.exe+".old"
	defer os.Remove(fresh)
	if err := os.WriteFile(fresh, image, 0o755); err != nil {
		return err
	}
	if err := u.check(fresh, want); err != nil {
		return err
	}
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(u.exe, old); err != nil {
		return err
	}
	if err := os.Rename(fresh, u.exe); err != nil {
		return errors.Join(err, os.Rename(old, u.exe))
	}
	return nil
}

// undoUpdate brings the previous program back.
func undoUpdate(exe string) error {
	os.Remove(exe)
	return os.Rename(exe+".old", exe)
}

// forgetOldProgram deletes the previous program once it has ended.
func forgetOldProgram(exe string) {
	for range 20 {
		if err := os.Remove(exe + ".old"); err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(time.Second)
	}
}

// tryProgram makes sure that a new program runs on this computer at all, and
// that no antivirus has taken it away, before it replaces the old one.
func tryProgram(path string, want program) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, path, "-version")
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // no console
	out, err := c.Output()
	if err != nil {
		return fmt.Errorf("nova verzija ne može da se pokrene: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != strconv.FormatInt(want.Build, 10) {
		return fmt.Errorf("stigla je pogrešna verzija (%.40q)", got)
	}
	return nil
}

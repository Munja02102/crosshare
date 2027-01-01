package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Moving to a newer version. A newer program can come from three places:
//
//   - GitHub, where this computer looks by itself (see online.go).
//   - the other computer. When they connect, each says when its program was
//     made, and the older one can get the newer program over the connection.
//   - the folder "nova" next to the program, where a finished version is left
//     by tools/release.ps1.
//
// Nothing happens before the person says yes, unless they have allowed updates
// at idle times. The other computer is trusted because the connection is:
// whoever has the key can control this computer anyway. For the same reason a
// version from GitHub counts only if it is signed with that key. The folder is as
// safe as the program itself, which lies right next to it.

// build is set with -ldflags "-X main.build=…" only to try updates out.
// Otherwise the time of the git commit counts.
var build string

//go:embed changelog.json
var changelog []byte

// Every version has a picture, art/<version>.svg. It may move, with CSS, and has
// {me}, {guest}, {bg}, {ink}, {inkme} and {inkguest} where colours belong.
//
//go:embed art
var artFiles embed.FS

// release is one version in the list of changes, newest first.
type release struct {
	Version string   `json:"version"`
	Date    string   `json:"date"`
	Title   string   `json:"title"`
	Items   []change `json:"items"`
	Paint   string   `json:"paint,omitempty"` // the ground: me, guest or black
	Art     string   `json:"art,omitempty"`   // the picture itself
}

type change struct {
	Kind string `json:"kind"` // novo, bolje or popravljeno
	Text string `json:"text"`
}

// program describes a copy of the program. Every later version must be able to
// read it, so fields may be added but never changed.
type program struct {
	Build   int64  // Unix time; 0 for a program made from unsaved changes
	Size    int64  // in bytes
	Sum     string // SHA-256
	Arch    string
	Version string    `json:",omitempty"` // for people; Build decides what is newer
	Notes   []release `json:",omitempty"`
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

// made says when the program was made.
func (p program) made() string {
	if p.Build == 0 {
		return "probna"
	}
	return time.Unix(p.Build, 0).Format("2.1.2006. 15:04")
}

// name is the version for people. Programs before 1.5 do not tell theirs.
func (p program) name() string {
	if p.Version != "" {
		return p.Version
	}
	return p.made()
}

func describeProgram(image []byte) program {
	sum := sha256.Sum256(image)
	return program{Size: int64(len(image)), Sum: hex.EncodeToString(sum[:]), Arch: runtime.GOARCH}
}

// thisProgram describes the running program.
func thisProgram(exe string) (program, error) {
	image, err := os.ReadFile(exe)
	if err != nil {
		return program{}, err
	}
	p := describeProgram(image)
	p.Build = buildTime()
	if err := json.Unmarshal(changelog, &p.Notes); err != nil || len(p.Notes) == 0 {
		return p, fmt.Errorf("spisak verzija nije ispravan: %w", err)
	}
	for i := range p.Notes {
		b, _ := artFiles.ReadFile("art/" + p.Notes[i].Version + ".svg")
		p.Notes[i].Art = string(b)
	}
	p.Version = p.Notes[0].Version
	return p, nil
}

// source is where a newer program lies.
type source string

const (
	fromNet    source = "net"
	fromPeer   source = "peer"
	fromFolder source = "folder"
)

const (
	updateLimit  = 2 * time.Minute
	folderName   = "nova"
	folderNotes  = "verzija.json" // written last, so its presence means that all is there
	newProgram   = "crosshare.exe"
	previousNote = ".old.json"
	crashNote    = ".bad.json" // which version had to be taken away again
)

type updater struct {
	exe     string
	send    func(...frame) error
	check   func(path string, want program) error // tries a new program out
	offered func(version string)                  // there is a newer program; empty when there is none any more
	restart func()                                // starts the new program

	mu     sync.Mutex
	mine   program
	theirs program   // the other computer's
	here   program   // the one in the folder
	read   time.Time // when the folder's note was written
	asked  time.Time // when an update began
	failed string
	told   int64 // the newest program the person has been told about

	net    *online    // nil if GitHub is not asked at all
	took   program    // the one that has just been installed
	bad    program    // the one that crashed and was taken away again
	web    program    // the one on GitHub
	tag    string     // of its note
	part   float64    // of it that has arrived
	next   time.Time  // when to look there again
	looks  sync.Mutex // one look at a time
	warned string     // the last trouble that was written down
}

func newUpdater(exe string, send func(...frame) error) *updater {
	u := &updater{exe: exe, send: send, check: tryProgram, offered: func(string) {}, restart: func() {}}
	var err error
	if u.mine, err = thisProgram(exe); err != nil {
		log.Print(err)
	}
	if b, err := os.ReadFile(exe + crashNote); err == nil {
		json.Unmarshal(b, &u.bad)
	}
	u.look()
	return u
}

// ready connects the updater with the rest of the program, which starts later.
func (u *updater) ready(offered func(version string), restart func()) {
	u.mu.Lock()
	u.offered, u.restart = offered, restart
	u.told = 0
	u.mu.Unlock()
	u.tell()
}

// tell lets the person know once about every newer program.
func (u *updater) tell() {
	u.mu.Lock()
	p, _ := u.best()
	if p.Build == u.told || p.Build != 0 && p.Build == u.bad.Build { // they have seen that one crash
		u.mu.Unlock()
		return
	}
	u.told = p.Build
	offered := u.offered
	u.mu.Unlock()
	if p.Build == 0 {
		offered("")
		return
	}
	log.Printf("ima nova verzija programa: %s", p.name())
	offered(p.name())
}

// best returns the newest program that could replace this one, and where it is.
// Of equal ones it takes the nearest. The caller holds mu.
func (u *updater) best() (p program, from source) {
	if u.mine.Build == 0 { // somebody is working on the program itself
		return program{}, ""
	}
	for _, c := range []struct {
		program
		from source
	}{{u.web, fromNet}, {u.theirs, fromPeer}, {u.here, fromFolder}} {
		if c.Build > u.mine.Build && c.Build >= p.Build && c.Arch == u.mine.Arch {
			p, from = c.program, c.from
		}
	}
	return p, from
}

// setOnline allows looking on GitHub, or forgets what was found there.
func (u *updater) setOnline(on bool) {
	u.mu.Lock()
	if on == u.next.IsZero() {
		u.next = time.Time{}
		if on {
			u.next = time.Now().Add(onlineFirst)
		}
	}
	if !on {
		u.web, u.tag = program{}, ""
	}
	u.mu.Unlock()
	u.tell()
}

// lookOnline looks on GitHub if it is time to.
func (u *updater) lookOnline() {
	u.mu.Lock()
	due := u.net != nil && u.mine.Build != 0 && !u.next.IsZero() && time.Now().After(u.next) && time.Since(u.asked) > updateLimit
	u.mu.Unlock()
	if due {
		u.search()
	}
}

// search looks on GitHub now and returns the version found there, or nothing if
// this one is as new.
func (u *updater) search() (version string, err error) {
	u.looks.Lock()
	defer u.looks.Unlock()
	u.mu.Lock()
	net, unfinished, tag := u.net, u.mine.Build == 0, u.tag
	u.mu.Unlock()
	if unfinished {
		return "", errors.New("ovo je probna verzija, ona se ne ažurira")
	}
	if net == nil {
		return "", errNoRelease
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, tag, err := net.look(ctx, tag)
	u.mu.Lock()
	wait := onlineEvery
	if err != nil {
		wait = onlineRetry
	}
	if !u.next.IsZero() {
		u.next = time.Now().Add(wait)
	}
	if err != nil {
		// Being offline is ordinary, so it is not worth a line every time.
		if m := err.Error(); m != u.warned {
			u.warned = m
			log.Printf("nova verzija se ne vidi: %s", m)
		}
		u.mu.Unlock()
		return "", err
	}
	u.warned = ""
	if p.Build != 0 {
		u.web, u.tag, u.failed = p, tag, ""
	}
	if u.web.Build > u.mine.Build && u.web.Arch == u.mine.Arch {
		version = u.web.name()
	}
	u.mu.Unlock()
	u.tell()
	return version, nil
}

// look reads what lies in the folder. The program there is not started until
// the person says yes.
func (u *updater) look() {
	note := filepath.Join(filepath.Dir(u.exe), folderName, folderNotes)
	var p program
	i, err := os.Stat(note)
	u.mu.Lock()
	same := err == nil && i.ModTime().Equal(u.read)
	u.mu.Unlock()
	if same {
		return
	}
	if err == nil {
		b, rerr := os.ReadFile(note)
		if rerr != nil || json.Unmarshal(b, &p) != nil {
			p = program{}
		}
	}
	u.mu.Lock()
	u.here, u.read = p, time.Time{}
	if err == nil {
		u.read = i.ModTime()
	}
	u.mu.Unlock()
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
	if _, from := u.best(); from == fromPeer {
		u.asked = time.Time{}
	}
	u.theirs = program{}
	u.mu.Unlock()
	u.tell()
}

// updateState is what the windows show all the time.
type updateState struct {
	State   string  `json:"state"` // "", offer, loading, older
	Version string  `json:"version"`
	From    source  `json:"from"`
	Part    float64 `json:"part"` // of it that has arrived, 0 if nobody knows
	Failed  string  `json:"failed"`
}

func (u *updater) state() updateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, from := u.best()
	s := updateState{Version: p.name(), From: from, Failed: u.failed}
	if s.Failed == "" && p.Build != 0 && p.Build == u.bad.Build {
		s.Failed = "verzija " + p.name() + " se srušila posle pokretanja, pa je vraćena " + u.mine.name()
	}
	switch {
	case p.Build != 0 && time.Since(u.asked) < updateLimit:
		s.State, s.Part = "loading", math.Round(u.part*100)/100
	case p.Build != 0:
		s.State = "offer"
	case u.theirs.Build != 0 && u.theirs.Build < u.mine.Build:
		s.State, s.Version = "older", u.theirs.name()
	}
	return s
}

// versions is what the window with the versions shows.
type versions struct {
	Mine     string        `json:"mine"`
	Made     string        `json:"made"`
	Theirs   string        `json:"theirs"` // empty if unknown
	Previous string        `json:"previous"`
	Auto     bool          `json:"auto"`
	Releases []shownChange `json:"releases"`
}

type shownChange struct {
	release
	State string `json:"state"` // new, mine or old
}

func (u *updater) versions() versions {
	u.mu.Lock()
	defer u.mu.Unlock()
	v := versions{Mine: u.mine.name(), Made: u.mine.made()}
	if u.theirs.Build != 0 {
		v.Theirs = u.theirs.name()
	}
	if p, err := u.previous(); err == nil {
		v.Previous = p.name()
	}
	have := map[string]bool{}
	for _, r := range u.mine.Notes {
		have[r.Version] = true
	}
	p, _ := u.best()
	for _, r := range p.Notes {
		if !have[r.Version] {
			v.Releases = append(v.Releases, shownChange{r, "new"})
		}
	}
	for i, r := range u.mine.Notes {
		state := "old"
		if i == 0 {
			state = "mine"
		}
		v.Releases = append(v.Releases, shownChange{r, state})
	}
	return v
}

// accept begins the move to the newest program.
func (u *updater) accept() error {
	u.mu.Lock()
	p, from := u.best()
	if p.Build == 0 {
		u.mu.Unlock()
		return errors.New("nema novije verzije")
	}
	if time.Since(u.asked) < updateLimit {
		u.mu.Unlock()
		return nil
	}
	u.asked, u.failed, u.part = time.Now(), "", 0
	net := u.net
	u.mu.Unlock()
	log.Printf("preuzimam verziju %s", p.name())
	switch from {
	case fromNet:
		go func() {
			image, err := net.fetch(p, func(part float64) {
				u.mu.Lock()
				u.part, u.asked = part, time.Now()
				u.mu.Unlock()
			})
			if err != nil {
				u.fail(err)
				return
			}
			u.take(image, p)
		}()
		return nil
	case fromFolder:
		go func() {
			image, err := os.ReadFile(filepath.Join(filepath.Dir(u.exe), folderName, newProgram))
			if err != nil {
				u.fail(err)
				return
			}
			u.take(image, p)
		}()
		return nil
	}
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
		u.mu.Unlock()
		u.tell()
	case msgProgramAsk:
		go u.give()
	case msgProgram:
		u.mu.Lock()
		want, from := u.best()
		wanted := from == fromPeer && !u.asked.IsZero()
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

// take puts a new program in place of this one.
func (u *updater) take(image []byte, want program) {
	got := describeProgram(image)
	if got.Size != want.Size || got.Sum != want.Sum || !bytes.HasPrefix(image, []byte("MZ")) {
		u.fail(errors.New("nova verzija nije stigla cela"))
		return
	}
	if err := u.install(image, want); err != nil {
		u.fail(err)
		return
	}
	log.Printf("program je ažuriran na verziju %s, ponovo ga pokrećem", want.name())
	u.mu.Lock()
	restart := u.restart
	u.mu.Unlock()
	restart()
}

// Windows does not let a running program be overwritten, but it can be renamed.
// The old one stays next to the new one, so that the person can go back.
func (u *updater) install(image []byte, want program) error {
	fresh, old := u.exe+".new", u.exe+".old"
	defer os.Remove(fresh)
	if err := os.WriteFile(fresh, image, 0o755); errors.Is(err, os.ErrPermission) {
		return errors.New("u folder programa sme da piše samo administrator; premesti crosshare.exe, na primer u Dokumente")
	} else if err != nil {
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
	os.Remove(u.exe + crashNote)
	u.mu.Lock()
	note, _ := json.Marshal(u.mine)
	u.took = program{Build: want.Build, Version: want.Version}
	u.mu.Unlock()
	return os.WriteFile(u.exe+previousNote, note, 0o600)
}

// previous describes the program that was replaced last. There is a note about
// it only if it can update itself again, so that nobody gets stuck with it.
func (u *updater) previous() (p program, err error) {
	b, err := os.ReadFile(u.exe + previousNote)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if i, err := os.Stat(u.exe + ".old"); err != nil || i.Size() != p.Size {
		return p, errors.New("prethodna verzija više nije sačuvana")
	}
	return p, nil
}

// goBack returns to the previous program. The present one becomes the previous.
func (u *updater) goBack() error {
	u.mu.Lock()
	p, err := u.previous()
	u.mu.Unlock()
	if err != nil {
		return errors.New("prethodna verzija nije sačuvana")
	}
	image, err := os.ReadFile(u.exe + ".old")
	if err != nil {
		return err
	}
	if got := describeProgram(image); got.Sum != p.Sum {
		return errors.New("prethodna verzija je oštećena")
	}
	if err := u.install(image, p); err != nil {
		return err
	}
	log.Printf("vraćena je verzija %s, ponovo je pokrećem", p.name())
	u.mu.Lock()
	restart := u.restart
	u.mu.Unlock()
	restart()
	return nil
}

// undoUpdate brings the previous program back when the new one cannot start.
func undoUpdate(exe string) error {
	os.Remove(exe)
	os.Remove(exe + previousNote)
	return os.Rename(exe+".old", exe)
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

var errUnfinished = errors.New("program je napravljen od nesačuvanih izmena, prvo komituj")

// describeTo writes the note that goes with this program into the folder.
func describeTo(path string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := thisProgram(exe)
	if err != nil {
		return err
	}
	if p.Build == 0 {
		return errUnfinished
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

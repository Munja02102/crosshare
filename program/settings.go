package main

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The settings window is a web page in an Edge window without the browser's
// controls. The page is served only to this computer, only while the window is
// open, and only to whoever knows the token made for that window.

//go:embed settings.html
var settingsPage []byte

//go:embed versions.html
var versionsPage []byte

// theme.css is what the two pages share. It is put into both, so that a page is
// one file and loads nothing.
//
//go:embed theme.css
var themeCSS []byte

func init() {
	for _, p := range []*[]byte{&settingsPage, &versionsPage} {
		*p = bytes.Replace(*p, []byte("/*THEME*/"), themeCSS, 1)
	}
}

type settings struct {
	path    string
	live    func() live
	apply   func(config) // takes over what can change while running
	restart func()       // starts the program again, for everything else
	launch  func(url string) error
	pause   func(on bool)
	update  interface { // newer and older versions of the program
		accept() error
		goBack() error
		versions() versions
		search() (version string, err error)
	}
	takeBack func(window uint32) // ends the showing of a window on the other computer
	past     *history
	reuse    func(id uint32) bool // puts something from the history on the clipboard
	auto     interface {          // starting with Windows
		enabled() bool
		set(on bool) error
	}

	mu  sync.Mutex
	cfg config // what the program runs with now
	srv *http.Server
}

// live is what the window shows while people work. Places are parts of the
// desktop, from 0 to 1.
type live struct {
	Connected bool             `json:"connected"`
	Delay     float64          `json:"delay"` // of the network, in milliseconds
	Guest     string           `json:"guest"` // their name
	Away      bool             `json:"away"`  // I am on the other computer
	Me        [2]float64       `json:"me"`
	Present   bool             `json:"present"` // the guest is on this one
	Them      [2]float64       `json:"them"`
	See       [2]bool          `json:"see"` // I hold "look here", the guest does
	Files     []map[string]any `json:"files"`
	Windows   []shownWindow    `json:"windows"` // that have crossed
	Paused    bool             `json:"paused"`
	FarPaused bool             `json:"farPaused"` // the guest wants nobody to cross
	Odd       bool             `json:"odd"`       // the other program is too different to work with
	Update    updateState      `json:"update"`
	Peer      string           `json:"peer"`
	Copied    uint32           `json:"copied"` // changes with the list of what has been copied
}

const settingsIdle = time.Minute // the page is gone when nothing has listened for this long

// open shows a page of the window: "/" or "/verzije". An older window stops
// working and closes.
func (s *settings) open(page string) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	host, token := ln.Addr().String(), rand.Text()
	p := &settingsServer{settings: s, host: host, token: token}
	p.seen.Store(time.Now().UnixNano())
	srv := &http.Server{Handler: p.handler(), ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	s.close()
	s.mu.Lock()
	s.srv = srv
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { srv.Serve(ln); close(done) }()
	go func() {
		t := time.NewTicker(settingsIdle / 10)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if p.open.Load() == 0 && time.Since(time.Unix(0, p.seen.Load())) > settingsIdle {
					srv.Close()
				}
			}
		}
	}()
	// The part after # stays in the browser and is never sent as an address.
	return s.launch("http://" + host + page + "#" + token)
}

func (s *settings) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		s.srv.Close()
		s.srv = nil
	}
}

// save checks and stores new settings. It reports whether they need a restart.
func (s *settings) save(c config) (restart bool, err error) {
	c.Peer, c.Key, c.Name = strings.TrimSpace(c.Peer), strings.TrimSpace(c.Key), strings.TrimSpace(c.Name)
	if err := c.check(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := c.write(s.path); err != nil {
		return false, err
	}
	o := s.cfg
	if c.Peer != o.Peer || c.Port != o.Port || c.PeerSide != o.PeerSide || c.Key != o.Key {
		return true, nil
	}
	s.cfg = c
	s.apply(c)
	return false, nil
}

// learn replaces the address of the other computer after it was found at a new
// one. An empty address stays empty: then the program looks for it every time.
func (s *settings) learn(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := readConfig(s.path)
	if err != nil || c.Peer == "" || c.Peer == address {
		return
	}
	c.Peer = address
	if err := c.write(s.path); err != nil {
		log.Printf("nova adresa nije sačuvana: %v", err)
		return
	}
	s.cfg.Peer = address
	log.Printf("drugi računar sada ima adresu %s, zapamtio sam je", address)
}

// now returns the settings the program runs with.
func (s *settings) now() config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *settings) peer() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Peer
}

// settingsServer answers one settings window.
type settingsServer struct {
	*settings
	host, token string
	open        atomic.Int32 // pages listening now
	seen        atomic.Int64 // when one last did
	slow        atomic.Bool  // nobody is looking at the page now
}

func (p *settingsServer) handler() http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET /state", p.state)
	private.HandleFunc("GET /alive", p.alive)
	private.HandleFunc("POST /save", p.saved)
	private.HandleFunc("POST /autostart", p.autostarted)
	private.HandleFunc("POST /pause", p.pausing)
	private.HandleFunc("POST /update", p.updating)
	private.HandleFunc("POST /previous", p.goingBack)
	private.HandleFunc("GET /versions", p.listed)
	private.HandleFunc("POST /search", p.searching)
	private.HandleFunc("POST /window", p.windowBack)
	private.HandleFunc("POST /pace", p.paced)
	private.HandleFunc("GET /copied", p.copied)
	private.HandleFunc("POST /copied", p.copiedOrder)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.Host != p.host { // a web site that points its own name here
			http.Error(w, "", http.StatusForbidden)
			return
		}
		if page := map[string][]byte{"/": settingsPage, "/verzije": versionsPage}[r.URL.Path]; r.Method == http.MethodGet && page != nil {
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			w.Write(page)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(p.token)) != 1 {
			http.Error(w, "", http.StatusForbidden)
			return
		}
		private.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (p *settingsServer) state(w http.ResponseWriter, _ *http.Request) {
	// The file may have been edited by hand since the program started.
	c, err := readConfig(p.path)
	if err != nil {
		p.mu.Lock()
		c = p.cfg
		p.mu.Unlock()
	}
	p.mu.Lock()
	running := p.cfg
	p.mu.Unlock()
	reply(w, http.StatusOK, map[string]any{"config": c, "running": running, "ips": localIPs(), "computer": config{}.name(), "autostart": p.auto.enabled(), "version": p.update.versions().Mine})
}

func (p *settingsServer) pausing(w http.ResponseWriter, r *http.Request) {
	var want struct{ On *bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&want); err != nil || want.On == nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "nije jasno da li da se uključi"})
		return
	}
	p.pause(*want.On)
	reply(w, http.StatusOK, map[string]any{"paused": *want.On})
}

func (p *settingsServer) updating(w http.ResponseWriter, _ *http.Request) {
	if err := p.update.accept(); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{})
}

func (p *settingsServer) searching(w http.ResponseWriter, _ *http.Request) {
	v, err := p.update.search()
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{"version": v})
}

// copied lists what has been copied. The page gets only the beginning of a text.
func (p *settingsServer) copied(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]any{}
	for _, c := range p.past.all() {
		out = append(out, map[string]any{"id": c.id, "text": c.line(), "w": c.w, "h": c.h, "mine": c.mine})
	}
	reply(w, http.StatusOK, out)
}

func (p *settingsServer) copiedOrder(w http.ResponseWriter, r *http.Request) {
	var want struct {
		Use, Forget uint32
		Clear       bool
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&want)
	switch {
	case err == nil && want.Clear:
		p.past.forget(0)
	case err == nil && want.Forget != 0:
		p.past.forget(want.Forget)
	case err == nil && want.Use != 0 && p.reuse(want.Use):
	default:
		reply(w, http.StatusBadRequest, map[string]any{"error": "toga više nema na spisku"})
		return
	}
	reply(w, http.StatusOK, map[string]any{})
}

// paced lets a page that nobody looks at hear less often what is going on.
func (p *settingsServer) paced(w http.ResponseWriter, r *http.Request) {
	var want struct{ Slow bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&want); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "nije jasno koliko cesto"})
		return
	}
	p.slow.Store(want.Slow)
	reply(w, http.StatusOK, map[string]any{})
}

func (p *settingsServer) windowBack(w http.ResponseWriter, r *http.Request) {
	var want struct{ ID uint32 }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&want); err != nil || want.ID == 0 {
		reply(w, http.StatusBadRequest, map[string]any{"error": "nije jasno koji prozor"})
		return
	}
	p.takeBack(want.ID)
	reply(w, http.StatusOK, map[string]any{})
}

func (p *settingsServer) listed(w http.ResponseWriter, _ *http.Request) {
	v := p.update.versions()
	p.mu.Lock()
	v.Auto = p.cfg.AutoUpdate
	p.mu.Unlock()
	reply(w, http.StatusOK, v)
}

// goingBack also stops automatic updates, which would undo it at once.
func (p *settingsServer) goingBack(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	c := p.cfg
	p.mu.Unlock()
	c.AutoUpdate = false
	_, err := p.save(c)
	if err == nil {
		err = p.update.goBack()
	}
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{})
}

func (p *settingsServer) autostarted(w http.ResponseWriter, r *http.Request) {
	var want struct{ On *bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&want); err != nil || want.On == nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "nije jasno da li da se uključi"})
		return
	}
	if err := p.auto.set(*want.On); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{"autostart": p.auto.enabled()})
}

func (p *settingsServer) saved(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	c := p.cfg
	p.mu.Unlock()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&c); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "podešavanja nisu ispravno popunjena"})
		return
	}
	restart, err := p.save(c)
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{"restart": restart})
	if restart {
		time.AfterFunc(300*time.Millisecond, p.restart) // the answer must get out first
	}
}

// alive tells the page what is going on for as long as the page is open.
func (p *settingsServer) alive(w http.ResponseWriter, r *http.Request) {
	p.open.Add(1)
	defer func() { p.seen.Store(time.Now().UnixNano()); p.open.Add(-1) }()
	out := http.NewResponseController(w)
	t := time.NewTicker(40 * time.Millisecond)
	defer t.Stop()
	var last []byte
	for n := 0; ; n++ {
		if n%25 == 0 || !p.slow.Load() {
			v := p.live()
			v.Peer = p.peer()
			if now, _ := json.Marshal(v); !bytes.Equal(now, last) {
				last = now
				if _, err := w.Write(append(now, '\n')); err != nil || out.Flush() != nil {
					return
				}
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
		}
	}
}

// openPage shows a page in a window of its own. Edge comes with Windows; its
// separate profile keeps the user's tabs and extensions out of it.
func openPage(url string) error {
	if cache, err := os.UserCacheDir(); err == nil {
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), cache} {
			for _, exe := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
				exe = filepath.Join(root, exe)
				if _, err := os.Stat(exe); root == "" || err != nil {
					continue
				}
				c := exec.Command(exe, "--app="+url, "--user-data-dir="+filepath.Join(cache, "CrosShare", "prozor"), "--window-size=1200,880",
					"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-sync", "--disable-background-mode")
				if c.Start() == nil {
					go c.Wait()
					return nil
				}
			}
		}
	}
	return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start()
}

package main

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ourKey = "correct-key-correct-key"

// shelf plays GitHub: it serves whatever lies in files.
type shelf struct {
	*httptest.Server
	files map[string][]byte
	asked atomic.Int32 // whole notes that were sent
	seen  []http.Header
}

func newShelf(t *testing.T) *shelf {
	s := &shelf{files: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.seen = append(s.seen, r.Header.Clone())
		b, ok := s.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		tag := `"` + describeProgram(b).Sum + `"`
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.URL.Path == "/"+onlineNote {
			s.asked.Add(1)
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *shelf) put(t *testing.T, image string, build int64, version, key string) program {
	t.Helper()
	p := describeProgram([]byte(image))
	p.Build, p.Version, p.Notes = build, version, []release{{Version: version, Title: "Sa GitHub-a"}}
	note, err := signProgram(p, key)
	if err != nil {
		t.Fatal(err)
	}
	s.files = map[string][]byte{onlineNote: note, p.file(): []byte(image)}
	return p
}

func onlineUpdater(t *testing.T, s *shelf) (*updater, chan bool) {
	t.Helper()
	u, _, restarted := updatePair(t)
	var err error
	if u.net, err = newOnline(s.URL+"/", ourKey); err != nil {
		t.Fatal(err)
	}
	u.setOnline(true)
	return u, restarted
}

// The whole way without the other computer: found, offered, fetched, replaced.
func TestVersionFromGitHub(t *testing.T) {
	s := newShelf(t)
	u, restarted := onlineUpdater(t, s)
	var offers []string
	u.offered = func(v string) { offers = append(offers, v) }
	if v, err := u.search(); err != errNoRelease || v != "" {
		t.Error("an empty shelf gave", v, err)
	}
	image := "MZ" + strings.Repeat("from the internet ", 20_000)
	s.put(t, image, 5000, "5.0", ourKey)
	u.lookOnline()
	if s.asked.Load() != 0 {
		t.Error("it looked although it was not time yet")
	}
	for range 3 {
		if v, err := u.search(); err != nil || v != "5.0" {
			t.Fatal(v, err)
		}
	}
	if s.asked.Load() != 1 {
		t.Errorf("the same note was read %d times", s.asked.Load())
	}
	if st := u.state(); st.State != "offer" || st.From != fromNet || st.Version != "5.0" || !slices.Equal(offers, []string{"5.0"}) {
		t.Fatalf("state %+v, offers %q", st, offers)
	}
	if v := u.versions(); v.Releases[0].State != "new" || v.Releases[0].Title != "Sa GitHub-a" {
		t.Errorf("shown %+v", v.Releases[0])
	}
	u.disconnected() // the other computer has nothing to do with it
	if err := u.accept(); err != nil {
		t.Fatal(err)
	}
	waitRestart(t, u, restarted)
	if content(u.exe) != image || content(u.exe+".old") != "MZ old" {
		t.Error("the wrong program was installed")
	}
	if u.state().Part != 1 {
		t.Errorf("only %v of it was counted", u.state().Part)
	}
	for _, h := range s.seen {
		if h.Get("User-Agent") != "CrosShare" || h.Get("Cookie") != "" || h.Get("Referer") != "" {
			t.Errorf("a request says too much: %v", h)
		}
	}
}

func TestOnlyOurVersionsCount(t *testing.T) {
	s := newShelf(t)
	u, restarted := onlineUpdater(t, s)
	bad := func(name string) {
		t.Helper()
		if v, err := u.search(); v != "" || err == nil || u.state().State != "" {
			t.Errorf("%s: found %q, %v, state %+v", name, v, err, u.state())
		}
	}
	s.put(t, "MZ evil", 5000, "5.0", "another-key-another-key")
	bad("somebody else's key")
	s.put(t, "MZ good", 5000, "5.0", ourKey)
	var n posted
	json.Unmarshal(s.files[onlineNote], &n)
	n.Note = []byte(strings.Replace(string(n.Note), "5.0", "6.0", 1))
	s.files[onlineNote], _ = json.Marshal(n)
	bad("a changed note")
	s.files[onlineNote] = []byte("<html>")
	bad("not a note at all")

	s.put(t, "MZ older", 500, "0.5", ourKey)
	if v, err := u.search(); v != "" || err != nil || u.state().State != "" {
		t.Error("an older version was offered", v, err)
	}

	// The note is ours, but the program behind it is not.
	p := s.put(t, "MZ good", 5000, "5.0", ourKey)
	s.files[p.file()] = []byte("MZ evil")
	if v, err := u.search(); v != "5.0" || err != nil {
		t.Fatal(v, err)
	}
	u.accept()
	if !eventually(3*time.Second, func() bool { return u.state().Failed != "" }) || content(u.exe) != "MZ old" || len(restarted) != 0 {
		t.Errorf("a wrong program was taken: %+v", u.state())
	}
	delete(s.files, p.file())
	u.accept()
	if !eventually(3*time.Second, func() bool { return strings.Contains(u.state().Failed, "još nije na GitHub-u") }) {
		t.Errorf("a missing program gave %+v", u.state())
	}
}

func TestLookingOnlineCanBeSwitchedOff(t *testing.T) {
	s := newShelf(t)
	s.put(t, "MZ web", 5000, "5.0", ourKey)
	u, _ := onlineUpdater(t, s)
	u.search()
	u.setOnline(false)
	if u.state().State != "" {
		t.Error("still offered")
	}
	u.lookOnline()
	if s.asked.Load() != 1 {
		t.Error("it looked although it may not")
	}
	u.setOnline(true)
	u.mu.Lock()
	u.next = time.Now().Add(-time.Second)
	u.mu.Unlock()
	u.lookOnline()
	if u.state().State != "offer" {
		t.Error("not offered again")
	}
	// The nearest copy of the same version is taken.
	u.theirs = u.web
	if u.state().From != fromPeer {
		t.Error("the other computer is nearer than GitHub")
	}
	u.here = u.web
	if u.state().From != fromFolder {
		t.Error("the folder is nearest")
	}
	s.Close()
	if _, err := u.search(); err != errOffline {
		t.Error("without the internet:", err)
	}
	u.mine.Build = 0
	if _, err := u.search(); err == nil {
		t.Error("an unfinished program looks for others")
	}
}

func TestSigningNeedsAFinishedProgram(t *testing.T) {
	c := defaultConfig()
	c.Key = ourKey
	p := filepath.Join(t.TempDir(), "config.json")
	c.write(p)
	out := filepath.Join(t.TempDir(), onlineNote)
	if err := signTo(out, p); err != errUnfinished {
		t.Error(err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a note was left")
	}
	k, _ := releaseKey(ourKey)
	b, _ := signProgram(program{Build: 7, Size: 9, Version: "7.0"}, ourKey)
	if got, err := readPosted(b, k.Public().(ed25519.PublicKey)); err != nil || got.Version != "7.0" {
		t.Error(got, err)
	}
	if strings.Contains(string(b), ourKey) {
		t.Error("the note gives the key away")
	}
}

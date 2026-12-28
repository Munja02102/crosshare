package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crossshare/internal/win"
)

func newTestLink(t *testing.T, key string) *link {
	t.Helper()
	c, err := tlsConfig(key)
	if err != nil {
		t.Fatal(err)
	}
	l := &link{cfg: c, onUp: func(bool) {}, onDown: func() {}, onFrame: func(frame) {}}
	rand.Read(l.me.node[:])
	return l
}

func listenOn(t *testing.T, l *link) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); l.stop() })
	go l.listen(ln)
	return ln.Addr().String()
}

// Both computers have the other's address and start together.
func TestBothSidesDialing(t *testing.T) {
	for i := range 15 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a, b := newTestLink(t, "correct-key-correct-key"), newTestLink(t, "correct-key-correct-key")
			a.me.right, a.me.hasPeer, b.me.hasPeer = true, true, true
			var got atomic.Int32
			b.onFrame = func(f frame) {
				if f.typ == msgEnter {
					got.Add(1)
				}
			}
			addrA, addrB := listenOn(t, a), listenOn(t, b)
			go a.dial(ctx, addrB)
			go b.dial(ctx, addrA)
			same := func() bool {
				x, y := a.session(), b.session()
				return x != nil && y != nil && x.id == y.id
			}
			if !eventually(5*time.Second, same) {
				t.Fatal("the two sides did not agree on a connection")
			}
			time.Sleep(1500 * time.Millisecond) // longer than the retry pause
			if !same() {
				t.Fatal("the connection did not last")
			}
			a.input(frame{msgEnter, encodeY(0.5)})
			if !eventually(time.Second, func() bool { return got.Load() == 1 }) {
				t.Fatal("the message did not arrive")
			}
		})
	}
}

// Only one direction gets through, as when one firewall blocks.
func TestOneDirectionIsEnough(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := newTestLink(t, "correct-key-correct-key"), newTestLink(t, "correct-key-correct-key")
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	dead.Close()
	go a.dial(ctx, dead.Addr().String())
	go b.dial(ctx, listenOn(t, a))
	if !eventually(5*time.Second, func() bool { return a.session() != nil && b.session() != nil }) {
		t.Fatal("no connection")
	}
}

func TestOwnAddressIsNoticed(t *testing.T) {
	a := newTestLink(t, "correct-key-correct-key")
	if _, err := a.dialOnce(context.Background(), listenOn(t, a)); !errors.Is(err, errSelf) {
		t.Fatal(err)
	}
}

func TestSidesAlwaysAgree(t *testing.T) {
	for i := range 16 {
		a, b := newTestLink(t, "correct-key-correct-key"), newTestLink(t, "correct-key-correct-key")
		a.me.right, b.me.right, a.me.hasPeer, b.me.hasPeer = i&1 != 0, i&2 != 0, i&4 != 0, i&8 != 0
		ups := make(chan bool, 2)
		a.onUp, b.onUp = func(r bool) { ups <- r }, func(r bool) { ups <- r }
		s, err := a.dialOnce(context.Background(), listenOn(t, b))
		if err != nil {
			t.Fatal(err)
		}
		go a.serve(s)
		if x, y := <-ups, <-ups; x == y {
			t.Errorf("case %d: both think the other one is on the same side", i)
		}
		a.stop()
	}
}

func TestWrongKeyIsRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host := newTestLink(t, "correct-key-correct-key")
	host.onUp = func(bool) { t.Error("a stranger got in") }
	go host.listen(ln)
	if _, err := newTestLink(t, "another-key-another-key").dialOnce(context.Background(), ln.Addr().String()); err == nil {
		t.Fatal("wrong key was accepted")
	}
}

func TestMovesAreMergedAndOrderKept(t *testing.T) {
	w := newWire(nil)
	mv := func(x, y int32) { w.post(frame{msgInput, encodeInput(event{kind: evMove, dx: x, dy: y})}) }
	mv(1, 2)
	mv(3, -5)
	click := event{kind: evButton, button: 4, down: true}
	w.post(frame{msgInput, encodeInput(click)})
	mv(7, 7)
	if len(w.q) != 3 {
		t.Fatalf("queue has %d messages", len(w.q))
	}
	if e := decodeInput(w.q[0].body); e.dx != 4 || e.dy != -3 {
		t.Fatalf("merged move is %+v", e)
	}
	if e := decodeInput(w.q[1].body); e.kind != click.kind || e.button != 4 || !e.down {
		t.Fatalf("click became %+v", e)
	}
}

// filePair joins two transfer ends directly.
func filePair(t *testing.T) (from, to *transfers, offers chan []byte) {
	offers = make(chan []byte, 1)
	from = newTransfers(t.TempDir(), func(fs ...frame) error {
		for _, f := range fs {
			if f.typ == msgOffer {
				offers <- f.body
			} else {
				to.frame(frame{f.typ, bytes.Clone(f.body)})
			}
		}
		return nil
	})
	to = newTransfers(t.TempDir(), func(fs ...frame) error {
		for _, f := range fs {
			from.frame(f)
		}
		return nil
	})
	return from, to, offers
}

func TestFilesAndFoldersArrive(t *testing.T) {
	src := t.TempDir()
	big := bytes.Repeat([]byte("CrossShare"), 100_000)
	files := map[string][]byte{"čšž đ.txt": []byte("zdravo"), "folder/pod/big.bin": big, "folder/empty": nil}
	for n, b := range files {
		p := filepath.Join(src, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, b, 0o600)
	}
	from, to, offers := filePair(t)
	from.announce([]string{filepath.Join(src, "čšž đ.txt"), filepath.Join(src, "folder")})
	d, err := to.offered(<-offers)
	if err != nil {
		t.Fatal(err)
	}
	if d.Files != 3 || d.Bytes != int64(len(big)+6) {
		t.Fatalf("offer is %+v", d.offer)
	}
	to.begin(d)
	select {
	case <-d.done:
	case <-time.After(10 * time.Second):
		t.Fatal("files did not arrive")
	}
	if d.err != nil {
		t.Fatal(d.err)
	}
	for n, b := range files {
		got, err := os.ReadFile(filepath.Join(d.dir, filepath.FromSlash(n)))
		if err != nil || !bytes.Equal(got, b) {
			t.Errorf("%s: %v, %d bytes", n, err, len(got))
		}
	}
}

func TestFilesCannotEscapeTheFolder(t *testing.T) {
	_, to, _ := filePair(t)
	for _, n := range []string{"..", "a/b", `a\b`, "C:", "x:stream", ""} {
		if _, err := to.offered([]byte(fmt.Sprintf(`{"ID":1,"Names":[%q]}`, n))); err == nil {
			t.Errorf("name %q was accepted", n)
		}
	}
	d, err := to.offered([]byte(`{"ID":2,"Names":["ok"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../evil", "ok/../../evil", "/evil", "C:/evil", "ok:stream"} {
		if err := d.accept(msgFile, []byte(fmt.Sprintf(`{"Path":%q}`, p))); err == nil {
			t.Errorf("path %q was accepted", p)
		}
	}
}

func TestBrokenConnectionEndsDownloads(t *testing.T) {
	to := newTransfers(t.TempDir(), func(...frame) error { return nil })
	d, err := to.offered([]byte(`{"ID":1,"Names":["a"]}`))
	if err != nil {
		t.Fatal(err)
	}
	to.begin(d)
	to.fail()
	select {
	case <-d.done:
	default:
		t.Fatal("a paste would hang forever")
	}
}

func TestConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	c, created, err := loadConfig(p)
	if err != nil || !created || len(c.Key) < 16 || c.Port != 23000 {
		t.Fatal(c, created, err)
	}
	again, created, err := loadConfig(p)
	if err != nil || created || again != c {
		t.Fatal(again, created, err)
	}
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), `"right"`, `"up"`, 1)), 0o600)
	if _, _, err := loadConfig(p); err == nil {
		t.Fatal("bad side was accepted")
	}
}

func TestEdgeNeedsAPush(t *testing.T) {
	b := win.Rect{Right: 1920, Bottom: 1080}
	for _, right := range []bool{true, false} {
		a := &arbiter{peerRight: right, edgePush: 50}
		p := &person{pos: win.Point{X: 1000}}
		// step moves by dx towards the other computer
		step := func(dx int32) bool {
			if !right {
				dx = -dx
			}
			raw := p.pos.X + dx
			c := a.pushes(p, p.pos.X, raw, b)
			p.pos = clamp(win.Point{X: raw}, b)
			return c
		}
		if step(3000) {
			t.Error("a swing to the edge crossed")
		}
		if step(30) || step(0) || !step(20) {
			t.Error("50 px at the edge should cross, 30 should not")
		}
		p.pushed = 0
		if step(40) || step(-1) || step(1) || step(40) {
			t.Error("moving back should start over")
		}
		p.pushAt = time.Now().Add(-time.Second)
		if step(40) {
			t.Error("a pause should start over")
		}
		p.buttons = 1
		if step(500) {
			t.Error("crossed while dragging")
		}
		p.buttons, a.edgePush, p.pos.X = 0, 0, 1000
		if !step(3000) {
			t.Error("0 should cross at once")
		}
	}
}

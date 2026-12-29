package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"crosshare/internal/win"
)

// What the program does most often, measured without touching the mouse:
// go test -run XXX -bench . -benchmem

func BenchmarkPanelPicture(b *testing.B) {
	p := &panel{texts: texts{}, k: 1, focus: -1}
	s := panelState{live: live{Connected: true, Delay: 1.8, Guest: "Milica", Me: [2]float64{.4, .5}}, Name: "Ana", Version: "2.0", My: [3]byte{0x2f, 0x9b, 0xff}, Their: [3]byte{0xff, 0x5a, 0x1f}, PeerRight: true}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		p.picture(s, -1, float64(i)/25)
	}
}

func BenchmarkStrip(b *testing.B) {
	t := texts{}
	b.ReportAllocs()
	for b.Loop() {
		stripPicture(t, 1200, 34, 1, "Milica", "Veoma dugačak naslov nekog dokumenta koji ne može da stane u traku prozora ni kad je prozor širok, jer ga je neko pisao baš tako dugačkog da bismo ovo izmerili", [3]byte{0x2f, 0x9b, 0xff}, false)
	}
}

func BenchmarkCircles(b *testing.B) {
	c := newCircles(0)
	c.color = [3]byte{0x2f, 0x9b, 0xff}
	c.measure(2 * circleReach)
	b.ReportAllocs()
	for b.Loop() {
		c.draw(700_000_000, 1)
	}
}

// Every move of a real mouse goes through this, up to 1000 times a second.
func BenchmarkPhysicalMove(b *testing.B) {
	a := newArbiter(true)
	pt := win.CursorPos()
	b.ReportAllocs()
	for b.Loop() {
		a.physicalMove(pt)
	}
}

func BenchmarkFileTransfer(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := b.TempDir()
	const size = 64 << 20
	os.WriteFile(filepath.Join(dir, "veliki.bin"), make([]byte, size), 0o600)
	tc, err := tlsConfig("correct-key-correct-key")
	if err != nil {
		b.Fatal(err)
	}
	mk := func(n byte) *link {
		l := &link{cfg: tc, onDown: func() {}, onVideo: func(bool, frame) {}}
		l.me.node[0] = n
		return l
	}
	from, to := mk(1), mk(2)
	up := make(chan bool, 2)
	from.onUp, to.onUp = func(bool) { up <- true }, func(bool) { up <- true }
	send, receive := newTransfers(b.TempDir(), from.bulk), newTransfers(b.TempDir(), to.bulk)
	loads := make(chan *download, 1)
	from.onFrame = send.frame
	to.onFrame = func(f frame) {
		if f.typ == msgOffer {
			if d, err := receive.offered(f.body); err == nil {
				loads <- d
			}
			return
		}
		receive.frame(f)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()
	go to.listen(ln)
	go from.dial(ctx, ln.Addr().String())
	<-up
	<-up
	b.SetBytes(size)
	b.ReportAllocs()
	for b.Loop() {
		send.announce([]string{filepath.Join(dir, "veliki.bin")})
		d := <-loads
		receive.begin(d)
		if <-d.done; d.err != nil {
			b.Fatal(d.err)
		}
	}
	cancel()
	from.stop()
}

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// The two computers share one TCP port and open two connections on it: one for
// input, which must never wait, and one for the clipboard and files. A third one
// for the pictures of windows is there only while a window is shown.
// Both are TLS 1.3. Each side proves that it knows the key from the config, so
// nobody else on the network can connect or listen in.

const protocolVersion = 2

const (
	msgPing  = 1
	msgInput = 2
	msgEnter = 3 // the sender's person crosses to this computer
	msgLeave = 4 // your person comes back to you
	msgExit  = 5 // the sender's person went home by hotkey

	// Older versions ignore these.
	msgLook  = 6 // how the sender's person wants their cursor here, and who they are
	msgDrag  = 7 // the sender's person is carrying files; the offer with this number follows
	msgPong  = 8 // the answer to a ping
	msgPause = 9 // the sender's person wants nobody to cross, or allows it again

	msgClip  = 10
	msgOffer = 11
	msgFetch = 12
	msgFile  = 13
	msgData  = 14
	msgEnd   = 15
	msgRead  = 16 // asks for part of a file
	msgChunk = 17 // the part

	// Windows shown on the other computer, see mirror.go. Older versions ignore
	// these too, and never get anything on the third connection.
	msgWindows  = 18 // the sender can show windows
	msgWindow   = 19 // an order about one window
	msgWindowIn = 20 // mouse and keyboard for a window of the receiver

	msgSee = 21 // the sender's person holds "look here", or has let go

	msgHot  = 22 // the sender's person, who is here, pressed a shortcut
	msgOpen = 23 // a page to open for the receiver

	// Computers with different protocols still connect, but only to exchange the
	// program. These numbers, frames and the first part of the hello must
	// therefore never change.
	msgVersion    = 30 // which program the sender has
	msgProgramAsk = 31
	msgProgram    = 32 // the whole program
)

const (
	maxFrame     = 100 << 20
	moveEvery    = 4 * time.Millisecond
	pingEvery    = time.Second
	deadAfter    = 5 * time.Second
	handshakeMax = 5 * time.Second
)

func tlsConfig(secret string) (*tls.Config, error) {
	// The label keeps the program's old spelling. Changing it changes the identity
	// made from the key, and the two computers would refuse each other.
	seed, err := hkdf.Key(sha256.New, []byte(secret), nil, "crossshare identity v1", ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	key := ed25519.NewKeyFromSeed(seed)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Unix(0, 0), NotAfter: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		ClientAuth:             tls.RequireAnyClientCert,
		SessionTicketsDisabled: true,
		// Names and issuers mean nothing here. The check that matters is below:
		// the other side must hold the same private key, made from the secret.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) == 1 {
				if pub, ok := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey); ok && pub.Equal(key.Public()) {
					return nil
				}
			}
			return errors.New("ključ (key) nije isti na oba računara")
		},
	}, nil
}

type frame struct {
	typ  byte
	body []byte
}

// wire is one connection.
type wire struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex // guards writes

	// Input goes through a queue, so the hook never waits for the network.
	qmu    sync.Mutex
	q      []frame
	kick   chan struct{}
	urgent chan struct{} // something other than a move was queued
	closed chan struct{}
	once   sync.Once
}

func newWire(c net.Conn) *wire {
	return &wire{c: c, r: bufio.NewReaderSize(c, 64<<10), kick: make(chan struct{}, 1), urgent: make(chan struct{}, 1), closed: make(chan struct{})}
}

func (w *wire) close() { w.once.Do(func() { close(w.closed); w.c.Close() }) }

func (w *wire) write(fs ...frame) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return writeFrames(w.c, fs...)
}

func writeFrames(w io.Writer, fs ...frame) error {
	n := 0
	for _, f := range fs {
		n += 5 + len(f.body)
	}
	buf := packing.Get().(*[]byte)
	b := slices.Grow((*buf)[:0], n)
	for _, f := range fs {
		b = binary.BigEndian.AppendUint32(b, uint32(len(f.body)))
		b = append(append(b, f.typ), f.body...)
	}
	_, err := w.Write(b)
	if cap(b) <= 1<<20 { // a whole program or a large picture is rare, so it is not kept
		*buf = b
		packing.Put(buf)
	}
	return err
}

// packing holds the memory in which messages are put together. Without it, every
// megabyte of a file would need three more for a moment.
var packing = sync.Pool{New: func() any { return new([]byte) }}

func isWindowMove(f frame) bool {
	return f.typ == msgWindowIn && len(f.body) == windowInSize && f.body[12] == byte(evMove)
}

func (w *wire) read() (frame, error) { return readFrame(w.r) }

func readFrame(r io.Reader) (frame, error) { return readFrameInto(r, nil) }

// readFrameInto puts parts of files into data, if it is there. They are written
// to the disk before the next message is read. All other messages may be kept.
func readFrameInto(r io.Reader, data *[]byte) (frame, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return frame{}, err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n > maxFrame {
		return frame{}, fmt.Errorf("prevelika poruka: %d", n)
	}
	var b []byte
	if data != nil && h[4] == msgData {
		*data = slices.Grow((*data)[:0], int(n))
		b = (*data)[:n]
	} else {
		b = make([]byte, n)
	}
	_, err := io.ReadFull(r, b)
	return frame{h[4], b}, err
}

// post queues a message without blocking. Mouse moves that have not been sent
// yet are added together.
func (w *wire) post(f frame) {
	w.qmu.Lock()
	if n := len(w.q); n > 0 && isMove(f) && isMove(w.q[n-1]) {
		a, b := decodeInput(w.q[n-1].body), decodeInput(f.body)
		a.dx, a.dy = a.dx+b.dx, a.dy+b.dy
		w.q[n-1].body = encodeInput(a)
	} else if n > 0 && isWindowMove(f) && isWindowMove(w.q[n-1]) && bytes.Equal(f.body[:4], w.q[n-1].body[:4]) {
		w.q[n-1] = f // it says where the mouse is, so the latest one is enough
	} else {
		w.q = append(w.q, f)
	}
	w.qmu.Unlock()
	if !isMove(f) {
		select {
		case w.urgent <- struct{}{}:
		default:
		}
	}
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

var started = time.Now()

func (w *wire) pump() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	var sent time.Time
	for {
		select {
		case <-w.closed:
			return
		case <-t.C:
			w.post(frame{msgPing, binary.BigEndian.AppendUint64(nil, uint64(time.Since(started)))})
		case <-w.kick:
		}
		// Some mice report 1000 times a second. Moves are added together and sent
		// 250 times a second; clicks and keys never wait.
		w.qmu.Lock()
		if len(w.q) == 1 && isMove(w.q[0]) {
			w.qmu.Unlock()
			if d := moveEvery - time.Since(sent); d > 0 {
				select {
				case <-time.After(d):
				case <-w.urgent:
				}
			}
			w.qmu.Lock()
		}
		q := w.q
		w.q = nil
		w.qmu.Unlock()
		if len(q) == 0 {
			continue
		}
		sent = time.Now()
		w.c.SetWriteDeadline(time.Now().Add(deadAfter))
		if w.write(q...) != nil {
			w.close()
			return
		}
	}
}

const inputSize = 20

func isMove(f frame) bool {
	return f.typ == msgInput && len(f.body) == inputSize && f.body[0] == byte(evMove)
}

func encodeInput(e event) []byte {
	b := make([]byte, inputSize)
	b[0] = byte(e.kind)
	for i, on := range []bool{e.down, e.ext, e.horiz} {
		if on {
			b[1] |= 1 << i
		}
	}
	b[2] = e.button
	binary.BigEndian.PutUint16(b[4:], e.vk)
	binary.BigEndian.PutUint16(b[6:], e.scan)
	binary.BigEndian.PutUint32(b[8:], uint32(e.dx))
	binary.BigEndian.PutUint32(b[12:], uint32(e.dy))
	binary.BigEndian.PutUint32(b[16:], uint32(e.wheel))
	return b
}

func decodeInput(b []byte) event {
	return event{
		kind: evKind(b[0]), down: b[1]&1 != 0, ext: b[1]&2 != 0, horiz: b[1]&4 != 0, button: b[2],
		vk: binary.BigEndian.Uint16(b[4:]), scan: binary.BigEndian.Uint16(b[6:]),
		dx: int32(binary.BigEndian.Uint32(b[8:])), dy: int32(binary.BigEndian.Uint32(b[12:])), wheel: int32(binary.BigEndian.Uint32(b[16:])),
	}
}

func validInput(b []byte) bool {
	return len(b) == inputSize && b[0] >= byte(evMove) && b[0] <= byte(evKey) && b[2] < 5
}

func encodeY(y float64) []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(min(max(y, 0), 1)*65535))
}

func decodeY(b []byte) float64 {
	if len(b) < 2 {
		return 0.5
	}
	return float64(binary.BigEndian.Uint16(b)) / 65535
}

// ---- sessions ----

// Both computers listen, and both dial if they know the other's address, so one
// working direction is enough. If both directions work, the two sides must pick
// the same connection: the one started by the computer with the higher id.

type identity struct {
	node    [16]byte // random, new on every start
	right   bool     // this computer says the other one is on its right
	hasPeer bool     // an address is set in the config
}

type session struct {
	id         [16]byte
	peer       identity
	odd        bool // the other side has a different protocol
	dialed     bool // started by this computer
	ctrl, bulk *wire
	addr       string // where it was dialed

	videoMu sync.Mutex
	video   *wire // only while windows are shown
	ended   bool
}

func (s *session) close() {
	s.ctrl.close()
	if s.bulk != nil {
		s.bulk.close()
	}
	s.videoMu.Lock()
	defer s.videoMu.Unlock()
	s.ended = true
	if s.video != nil {
		s.video.close()
	}
}

type link struct {
	cfg      *tls.Config
	me       identity
	protocol byte // 0 means protocolVersion; the tests change it

	onUp    func(peerRight bool)
	onDown  func()
	onFrame func(frame)
	onOdd   func(connected bool)   // like onUp and onDown, for a different protocol
	onVideo func(up bool, f frame) // the third connection came up, or brought something
	reached func(address string)   // a connection to this address was made

	delay atomic.Int64 // of the network, there and back, in nanoseconds

	mu     sync.Mutex
	cur    *session // in use
	latest *session // chosen; becomes cur as soon as the previous one has ended
	half   *session // input connection made, waiting for the second one
	active sync.Mutex
}

var errSelf = errors.New("to je adresa ovog računara; u peer upiši adresu drugog")

// session returns the connection that people can work over, or nil.
func (l *link) session() *session {
	if s := l.anySession(); s != nil && !s.odd {
		return s
	}
	return nil
}

func (l *link) anySession() *session { l.mu.Lock(); defer l.mu.Unlock(); return l.cur }

// program sends messages about the program itself, whatever the protocol.
func (l *link) program(fs ...frame) error {
	s := l.anySession()
	if s == nil {
		return errors.New("nema veze")
	}
	return s.bulk.write(fs...)
}

func (l *link) version() byte {
	if l.protocol != 0 {
		return l.protocol
	}
	return protocolVersion
}

func (l *link) busy() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.latest != nil }

// input sends without blocking.
func (l *link) input(f frame) {
	if s := l.session(); s != nil {
		s.ctrl.post(f)
	}
}

// bulk sends clipboard and file data and waits for the network.
func (l *link) bulk(fs ...frame) error {
	s := l.session()
	if s == nil {
		return errors.New("nema veze")
	}
	return s.bulk.write(fs...)
}

func (l *link) hello(kind byte, id [16]byte) frame {
	me := l.me
	b := append([]byte{l.version(), kind}, id[:]...)
	b = append(b, me.node[:]...)
	var flags byte
	if me.right {
		flags |= 1
	}
	if me.hasPeer {
		flags |= 2
	}
	return frame{0, append(b, flags)}
}

func (l *link) readHello(w *wire) (kind byte, id [16]byte, who identity, odd bool, err error) {
	f, err := w.read()
	if err != nil {
		return
	}
	if f.typ != 0 || len(f.body) < 35 {
		return 0, id, who, false, errors.New("nepoznat protokol")
	}
	copy(id[:], f.body[2:])
	copy(who.node[:], f.body[18:])
	who.right, who.hasPeer = f.body[34]&1 != 0, f.body[34]&2 != 0
	return f.body[1], id, who, f.body[0] != l.version(), nil
}

func (l *link) listen(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go l.accept(c)
	}
}

func (l *link) accept(c net.Conn) {
	c.SetDeadline(time.Now().Add(handshakeMax))
	t := tls.Server(c, l.cfg)
	if err := t.Handshake(); err != nil {
		log.Printf("odbijena veza sa %s: %v", c.RemoteAddr(), explain(err))
		c.Close()
		return
	}
	w := newWire(t)
	kind, id, who, odd, err := l.readHello(w)
	if werr := w.write(l.hello(kind, id)); err == nil {
		err = werr
	}
	if err != nil {
		log.Printf("veza sa %s nije uspela: %v", c.RemoteAddr(), err)
		w.close()
		return
	}
	if who.node == l.me.node {
		w.close()
		return
	}
	c.SetDeadline(time.Time{})
	if kind == 2 {
		if s := l.session(); s != nil && s.id == id {
			l.watchVideo(s, w)
		} else {
			w.close()
		}
		return
	}
	l.mu.Lock()
	if kind == 0 {
		if l.half != nil {
			l.half.close()
		}
		l.half = &session{id: id, peer: who, odd: odd, ctrl: w}
		l.mu.Unlock()
		return
	}
	s := l.half
	if s == nil || s.id != id {
		l.mu.Unlock()
		w.close()
		return
	}
	s.bulk, l.half = w, nil
	l.mu.Unlock()
	l.serve(s)
}

func (l *link) dial(ctx context.Context, addr string) {
	l.dialAny(ctx, func() []string { return []string{addr} })
}

// dialAny keeps trying the addresses, which may change all the time.
func (l *link) dialAny(ctx context.Context, addrs func() []string) {
	last, self := map[string]string{}, map[string]bool{}
	pause := func() {
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	for ; ctx.Err() == nil; pause() {
		for _, addr := range addrs() {
			if self[addr] || l.busy() || ctx.Err() != nil {
				continue
			}
			s, err := l.dialOnce(ctx, addr)
			if errors.Is(err, errSelf) {
				log.Printf("%s: %v", addr, err)
				self[addr] = true
				continue
			}
			if err != nil {
				m := explain(err).Error()
				if throughVPN(addr) {
					m = "VPN (na primer GlobalProtect) preuzima lokalnu mrežu, pa drugi računar nije dostupan dok je VPN uključen; pristup lokalnoj mreži može da dozvoli samo onaj ko održava VPN"
				}
				if m != last[addr] && ctx.Err() == nil && !l.busy() {
					last[addr] = m
					log.Printf("ne mogu da se povežem na %s: %s (pokušavam ponovo, a i čekam da se drugi poveže)", addr, m)
				}
				continue
			}
			delete(last, addr)
			if l.reached != nil {
				l.reached(addr)
			}
			l.serve(s)
		}
	}
}

// explain says what the usual network errors mean here.
func explain(err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, syscall.Errno(10061)): // WSAECONNREFUSED
		return errors.New("računar radi, ali CrosShare na njemu nije pokrenut ili je port drugačiji")
	case errors.As(err, &ne) && ne.Timeout():
		return errors.New("nema odgovora; proveri IP, da li je program tamo pokrenut i da li ga firewall propušta")
	case strings.Contains(err.Error(), "bad certificate"):
		return errors.New("ključ (key) nije isti na oba računara")
	}
	return err
}

func (l *link) dialOnce(ctx context.Context, addr string) (*session, error) {
	s := &session{dialed: true, addr: addr}
	rand.Read(s.id[:])
	for kind := byte(0); kind < 2; kind++ {
		w, err := l.connect(ctx, addr, kind, s)
		if err != nil {
			if s.ctrl != nil {
				s.close()
			}
			return nil, err
		}
		if kind == 0 {
			s.ctrl = w
		} else {
			s.bulk = w
		}
	}
	return s, nil
}

// connect makes one of the connections of a session.
func (l *link) connect(ctx context.Context, addr string, kind byte, s *session) (*wire, error) {
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: handshakeMax}, Config: l.cfg}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	w := newWire(c)
	c.SetDeadline(time.Now().Add(handshakeMax))
	var who identity
	var odd bool
	if err = w.write(l.hello(kind, s.id)); err == nil {
		_, _, who, odd, err = l.readHello(w)
	}
	if err == nil && who.node == l.me.node {
		err = errSelf
	}
	if err != nil {
		w.close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	if kind < 2 {
		s.peer, s.odd = who, odd
	}
	return w, nil
}

// ---- the connection for pictures ----

// openVideo makes the third connection if it is not there. Only the computer
// that made the first two can do it, because the other direction may be blocked.
// It returns false if the other computer has to be asked.
func (l *link) openVideo() bool {
	s := l.session()
	if s == nil {
		return true
	}
	if s.videoWire() != nil {
		return true
	}
	if !s.dialed {
		return false
	}
	go func() {
		w, err := l.connect(context.Background(), s.addr, 2, s)
		if err != nil {
			log.Printf("veza za sliku prozora nije uspela: %v", explain(err))
			return
		}
		l.watchVideo(s, w)
	}()
	return true
}

func (s *session) videoWire() *wire { s.videoMu.Lock(); defer s.videoMu.Unlock(); return s.video }

// watchVideo reads the third connection until it breaks.
func (l *link) watchVideo(s *session, w *wire) {
	s.videoMu.Lock()
	if s.ended || s.video != nil {
		s.videoMu.Unlock()
		w.close()
		return
	}
	s.video = w
	s.videoMu.Unlock()
	l.onVideo(true, frame{})
	for {
		f, err := w.read()
		if err != nil {
			break
		}
		l.onVideo(false, f)
	}
	w.close()
	s.videoMu.Lock()
	if s.video == w {
		s.video = nil
	}
	s.videoMu.Unlock()
	l.onVideo(false, frame{}) // it is gone
}

// video sends a picture, or drops it if the connection is not there.
func (l *link) video(fs ...frame) {
	if s := l.session(); s != nil {
		if w := s.videoWire(); w != nil {
			w.c.SetWriteDeadline(time.Now().Add(deadAfter))
			if w.write(fs...) != nil {
				w.close()
			}
		}
	}
}

func (l *link) hasVideo() bool { s := l.session(); return s != nil && s.videoWire() != nil }

func (l *link) closeVideo() {
	if s := l.session(); s != nil {
		if w := s.videoWire(); w != nil {
			w.close()
		}
	}
}

// preferred reports whether both sides would keep s over its twin.
func (l *link) preferred(s *session) bool {
	return s.dialed == (bytes.Compare(l.me.node[:], s.peer.node[:]) > 0)
}

// choose makes s the session to use, or turns it down if a better one exists.
func (l *link) choose(s *session) bool {
	l.mu.Lock()
	old := l.latest
	if old != nil && old.peer.node == s.peer.node && l.preferred(old) && !l.preferred(s) {
		l.mu.Unlock()
		return false
	}
	l.latest = s
	l.mu.Unlock()
	if old != nil {
		old.close()
	}
	return true
}

// peerRight settles on which side the other computer is. If both configs name
// the same side, both computers must still reach the same answer.
func (l *link) peerRight(s *session) bool {
	if l.me.right != s.peer.right {
		return l.me.right
	}
	mine := !s.dialed
	a, b := hostOf(s.ctrl.c.LocalAddr()), hostOf(s.ctrl.c.RemoteAddr())
	if l.me.hasPeer != s.peer.hasPeer {
		mine = !l.me.hasPeer // the one that only waits was set up first
	} else if a != b {
		mine = a.Less(b)
	}
	who := "drugog"
	if mine {
		who = "ovog"
	}
	log.Printf("peer_side je isti na oba računara, važi podešavanje %s računara; na jednom treba left, na drugom right", who)
	if mine {
		return l.me.right
	}
	return !s.peer.right
}

func hostOf(a net.Addr) netip.Addr {
	p, _ := netip.ParseAddrPort(a.String())
	return p.Addr().Unmap()
}

// serve runs one session until it breaks.
func (l *link) serve(s *session) {
	if !l.choose(s) {
		s.close()
		return
	}
	l.active.Lock() // one session at a time, and "down" always precedes "up"
	defer l.active.Unlock()
	l.mu.Lock()
	if l.latest != s { // replaced while waiting
		l.mu.Unlock()
		s.close()
		return
	}
	l.cur = s
	l.mu.Unlock()
	if s.odd {
		if l.onOdd != nil {
			l.onOdd(true)
		}
	} else {
		l.onUp(l.peerRight(s))
	}
	go s.ctrl.pump()
	go func() {
		defer s.close()
		var data []byte
		for {
			f, err := readFrameInto(s.bulk.r, &data)
			if err != nil {
				return
			}
			l.pass(s, f)
		}
	}()
	for {
		waiting := time.Now()
		s.ctrl.c.SetReadDeadline(waiting.Add(deadAfter))
		f, err := s.ctrl.read()
		if err != nil {
			break
		}
		// Something arrives at least once a second while all is well.
		if gap := time.Since(waiting); gap > 2*pingEvery {
			log.Printf("mreža ili drugi računar su zastali %.1f s", gap.Seconds())
		}
		switch f.typ {
		case msgPing:
			s.ctrl.post(frame{msgPong, f.body})
		case msgPong:
			if len(f.body) == 8 {
				l.delay.Store(int64(time.Since(started)) - int64(binary.BigEndian.Uint64(f.body)))
			}
		default:
			l.pass(s, f)
		}
	}
	s.close()
	l.mu.Lock()
	l.cur = nil
	if l.latest == s {
		l.latest = nil
	}
	l.mu.Unlock()
	if !s.odd {
		l.onDown()
	} else if l.onOdd != nil {
		l.onOdd(false)
	}
}

// pass hands a message on, unless it belongs to a protocol we do not know.
func (l *link) pass(s *session, f frame) {
	if !s.odd || f.typ >= msgVersion && f.typ <= msgProgram {
		l.onFrame(f)
	}
}

func (l *link) stop() {
	if s := l.session(); s != nil {
		s.close()
	}
}

// ---- clipboard encoding ----

type clipPart struct {
	kind byte
	data []byte
}

// The kinds are places in the list of formats in clipboard.go. Other programs
// skip those they do not know.
const (
	partText    = 1
	partPicture = 4
	partSecret  = 200 // says that the rest should not be kept in any list
)

func encodeClip(parts []clipPart) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p.kind)
		b = binary.BigEndian.AppendUint32(b, uint32(len(p.data)))
		b = append(b, p.data...)
	}
	return b
}

func decodeClip(b []byte) ([]clipPart, error) {
	var out []clipPart
	r := bytes.NewReader(b)
	for r.Len() > 0 {
		var h [5]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		n := binary.BigEndian.Uint32(h[1:])
		if int64(n) > int64(r.Len()) {
			return nil, io.ErrUnexpectedEOF
		}
		d := make([]byte, n)
		io.ReadFull(r, d)
		out = append(out, clipPart{h[0], d})
	}
	return out, nil
}

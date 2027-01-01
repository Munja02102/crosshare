package main

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Finding the other computer. While there is no connection, each computer calls
// out to the whole local network over UDP. The call is signed with the key, so
// only the right computer understands it. That one answers and connects; the
// answer lets the first computer connect too, in case its firewall turns away
// what comes from outside but lets answers through. Nothing
// else depends on the call: somebody who repeats a recorded one only makes the
// program knock on their door, where they cannot prove that they know the key.

const (
	callEvery  = 2 * time.Second
	callLasts  = 10 * time.Second // an address is forgotten when no call has come for this long
	callPrefix = "CrosShare\x01"
	callSize   = len(callPrefix) + 1 + 16 + 2 + sha256.Size

	isCall   = 1
	isAnswer = 2 // is not answered itself
)

type finder struct {
	key    []byte
	node   [16]byte // this run of the program, to know our own calls
	port   int      // where this computer waits for connections
	conn   *net.UDPConn
	wanted func() bool // whether anybody has to be found now
	reach  func() []netip.AddrPort

	mu    sync.Mutex
	heard map[string]time.Time
}

// startFinder listens on the same port number as the program itself.
func startFinder(ctx context.Context, secret string, node [16]byte, bind string, port int, wanted func() bool) (*finder, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(bind), Port: port})
	if err != nil { // from any other port we cannot be called, but the answers still come
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(bind)})
	}
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "crosshare discovery v1", 32)
	if err != nil {
		conn.Close()
		return nil, err
	}
	f := &finder{key: key, node: node, port: port, conn: conn, wanted: wanted, heard: map[string]time.Time{}}
	f.reach = func() []netip.AddrPort { return broadcasts(port) }
	go f.listen()
	go f.callOut(ctx)
	return f, nil
}

func (f *finder) sign(b []byte) []byte {
	m := hmac.New(sha256.New, f.key)
	m.Write(b)
	return m.Sum(b)
}

func (f *finder) message(kind byte) []byte {
	b := append(append([]byte(callPrefix), kind), f.node[:]...)
	return f.sign(binary.BigEndian.AppendUint16(b, uint16(f.port)))
}

func (f *finder) callOut(ctx context.Context) {
	defer f.conn.Close()
	b := f.message(isCall)
	t := time.NewTicker(callEvery)
	defer t.Stop()
	for {
		if f.wanted() {
			for _, to := range f.reach() {
				f.conn.WriteToUDPAddrPort(b, to)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (f *finder) listen() {
	b := make([]byte, 1024)
	for {
		n, from, err := f.conn.ReadFromUDPAddrPort(b)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // Windows reports here that an earlier call reached nobody
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if kind, port, ok := f.understand(b[:n]); ok {
			if kind == isCall && f.wanted() {
				f.conn.WriteToUDPAddrPort(f.message(isAnswer), from)
			}
			f.mu.Lock()
			f.heard[net.JoinHostPort(from.Addr().Unmap().String(), strconv.Itoa(port))] = time.Now()
			f.mu.Unlock()
		}
	}
}

// understand checks a message and returns the port its sender waits on.
func (f *finder) understand(b []byte) (kind byte, port int, ok bool) {
	if len(b) != callSize || !bytes.HasPrefix(b, []byte(callPrefix)) {
		return 0, 0, false
	}
	body := b[:callSize-sha256.Size]
	if !hmac.Equal(f.sign(slices.Clone(body)), b) {
		return 0, 0, false
	}
	kind, rest := body[len(callPrefix)], body[len(callPrefix)+1:]
	port = int(binary.BigEndian.Uint16(rest[16:]))
	return kind, port, !bytes.Equal(rest[:16], f.node[:]) && port != 0
}

// found lists the addresses the other computer has called from lately.
func (f *finder) found() (out []string) {
	if !f.wanted() {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for a, at := range f.heard {
		if time.Since(at) > callLasts {
			delete(f.heard, a)
		} else {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

// broadcasts lists the addresses that reach everybody on the networks this
// computer is on.
func broadcasts(port int) (out []netip.AddrPort) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil || !p.Addr().Is4() || p.Addr().IsLoopback() || p.Bits() > 30 {
			continue
		}
		out = append(out, netip.AddrPortFrom(broadcastOf(p), uint16(port)))
	}
	return append(out, netip.AddrPortFrom(netip.AddrFrom4([4]byte{255, 255, 255, 255}), uint16(port)))
}

// detour reports whether what is meant for a computer on the same network leaves
// through another one, as it does when a VPN takes the local network over.
func detour(to, from netip.Addr, mine []netip.Prefix) bool {
	near := false
	for _, p := range mine {
		if p.Bits() <= 30 && p.Contains(to) {
			if p.Contains(from) {
				return false
			}
			near = true
		}
	}
	return near
}

// throughVPN asks Windows which way it would send something to addr. Nothing is
// sent. The way is only looked at: whoever runs the VPN decides about it.
func throughVPN(addr string) bool {
	to, err := netip.ParseAddrPort(addr)
	if err != nil {
		return false
	}
	c, err := net.Dial("udp", addr)
	if err != nil {
		return false
	}
	defer c.Close()
	var mine []netip.Prefix
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			mine = append(mine, p)
		}
	}
	return detour(to.Addr().Unmap(), hostOf(c.LocalAddr()), mine)
}

func broadcastOf(p netip.Prefix) netip.Addr {
	b := p.Addr().As4()
	v := binary.BigEndian.Uint32(b[:]) | uint32(1<<(32-p.Bits())-1)
	binary.BigEndian.PutUint32(b[:], v)
	return netip.AddrFrom4(b)
}

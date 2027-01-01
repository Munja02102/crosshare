package main

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var reach sync.Map // *finder â†’ other addresses to call

// callers makes finders on this computer that call each other directly, since
// there is no network here to call out to.
func callers(t *testing.T, ctx context.Context, wanted func() bool, keys ...string) []*finder {
	var fs []*finder
	for i, k := range keys {
		f, err := startFinder(ctx, k, [16]byte{byte(i + 1)}, "127.0.0.1", 0, func() bool { return false })
		if err != nil {
			t.Fatal(err)
		}
		f.conn.Close()
		fs = append(fs, f)
	}
	var to []netip.AddrPort
	for _, f := range fs {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		f.conn, f.port, f.wanted = c, 40000+int(f.node[0]), wanted
		to = append(to, c.LocalAddr().(*net.UDPAddr).AddrPort())
	}
	for _, f := range fs {
		f.reach = func() []netip.AddrPort { // itself too, as a broadcast does
			if v, ok := reach.Load(f); ok {
				return v.([]netip.AddrPort)
			}
			return to
		}
		go f.listen()
		go f.callOut(ctx)
	}
	return fs
}

func TestComputersFindEachOther(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var quiet atomic.Bool
	const key = "correct-key-correct-key"
	fs := callers(t, ctx, func() bool { return !quiet.Load() }, key, key, "another-key-another-key")
	if !eventually(5*time.Second, func() bool { return len(fs[0].found()) > 0 && len(fs[1].found()) > 0 }) {
		t.Fatal("they did not find each other")
	}
	time.Sleep(100 * time.Millisecond)
	for i, want := range [][]string{{"127.0.0.1:40002"}, {"127.0.0.1:40001"}, nil} {
		if got := fs[i].found(); !slices.Equal(got, want) {
			t.Errorf("computer %d found %q, not %q", i+1, got, want)
		}
	}
	fs[0].mu.Lock()
	fs[0].heard["127.0.0.1:40002"] = time.Now().Add(-callLasts - time.Second)
	fs[0].mu.Unlock()
	quiet.Store(true)
	if len(fs[1].found()) != 0 {
		t.Error("an address is offered although nobody is wanted")
	}
}

// One computer's firewall lets only answers in, so it never hears a call.
func TestAnswerIsEnough(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const key = "correct-key-correct-key"
	fs := callers(t, ctx, func() bool { return true }, key, key)
	only := fs[1].conn.LocalAddr().(*net.UDPAddr).AddrPort()
	reach.Store(fs[1], []netip.AddrPort{only})
	time.Sleep(100 * time.Millisecond)
	fs[0].mu.Lock()
	clear(fs[0].heard)
	fs[0].mu.Unlock()
	if !eventually(5*time.Second, func() bool { return slices.Equal(fs[0].found(), []string{"127.0.0.1:40002"}) }) {
		t.Fatal("the answer did not come")
	}
}

func TestFalseCallsAreIgnored(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f, err := startFinder(ctx, "correct-key-correct-key", [16]byte{1}, "127.0.0.1", 0, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	call := func(node byte) []byte {
		return f.sign(append(append([]byte(callPrefix), append([]byte{isCall, node}, make([]byte, 15)...)...), 0x59, 0xD8))
	}
	if kind, port, ok := f.understand(call(2)); !ok || port != 23000 || kind != isCall {
		t.Fatal("a good call was refused", port)
	}
	if _, _, ok := f.understand(call(1)); ok {
		t.Error("the program answers itself")
	}
	good := call(2)
	for i := range good {
		bad := slices.Clone(good)
		bad[i] ^= 1
		if _, _, ok := f.understand(bad); ok {
			t.Errorf("byte %d can be changed", i)
		}
	}
	for _, b := range [][]byte{nil, []byte("x"), good[:len(good)-1], append(slices.Clone(good), 0)} {
		if _, _, ok := f.understand(b); ok {
			t.Errorf("%d bytes were accepted", len(b))
		}
	}
}

func TestBroadcastAddress(t *testing.T) {
	for net, want := range map[string]string{"192.168.1.7/24": "192.168.1.255", "10.20.180.129/20": "10.20.191.255", "172.16.0.2/30": "172.16.0.3"} {
		if got := broadcastOf(netip.MustParsePrefix(net)).String(); got != want {
			t.Errorf("%s gave %s, not %s", net, got, want)
		}
	}
}

// A VPN may take the local network over. Then it is no use to look for a mistake
// in the address.
func TestDetourThroughVPN(t *testing.T) {
	var mine []netip.Prefix
	for _, s := range []string{"127.0.0.1/8", "192.168.1.7/24", "10.8.0.5/32"} {
		mine = append(mine, netip.MustParsePrefix(s))
	}
	for _, c := range []struct {
		to, from string
		want     bool
	}{
		{"192.168.1.9", "192.168.1.7", false}, // straight
		{"192.168.1.9", "10.8.0.5", true},
		{"192.168.2.9", "10.8.0.5", false}, // not a neighbour, so it has to go through something
		{"10.8.0.5", "10.8.0.5", false},
	} {
		if got := detour(netip.MustParseAddr(c.to), netip.MustParseAddr(c.from), mine); got != c.want {
			t.Errorf("from %s to %s: %v", c.from, c.to, got)
		}
	}
	if throughVPN("127.0.0.1:23000") || throughVPN("nema") {
		t.Error("this computer is not behind a VPN from itself")
	}
}

// Another program has the port, but this computer can still call and be answered.
func TestFinderWithoutItsPort(t *testing.T) {
	taken, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	port := taken.LocalAddr().(*net.UDPAddr).Port
	f, err := startFinder(ctx, "correct-key-correct-key", [16]byte{1}, "127.0.0.1", port, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if got := f.conn.LocalAddr().(*net.UDPAddr).Port; got == port || got == 0 {
		t.Error("it has port", got)
	}
}

// The address in the config is dead, but the other computer has called.
func TestFoundAddressConnects(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := newTestLink(t, "correct-key-correct-key"), newTestLink(t, "correct-key-correct-key")
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	dead.Close()
	there := listenOn(t, b)
	var calling atomic.Bool
	reached := make(chan string, 5)
	a.reached = func(s string) { reached <- s }
	go a.dial(ctx, dead.Addr().String())
	go a.dialAny(ctx, func() []string {
		if calling.Load() {
			return []string{dead.Addr().String(), there}
		}
		return nil
	})
	time.Sleep(100 * time.Millisecond)
	calling.Store(true)
	if !eventually(8*time.Second, func() bool { return a.session() != nil && b.session() != nil }) {
		t.Fatal("no connection")
	}
	if got := <-reached; got != there {
		t.Errorf("reached %s, not %s", got, there)
	}
}

func TestNewAddressIsRemembered(t *testing.T) {
	s, open, applied, restarts := testSettings(t)
	s.learn("10.0.0.9")
	if c, _ := readConfig(s.path); c.Peer != "" {
		t.Error("an empty address must stay empty")
	}
	c := s.cfg
	c.Peer, c.CursorSize = "10.0.0.2", 77
	c.write(s.path)
	s.cfg = c
	s.learn("10.0.0.9")
	if c, _ := readConfig(s.path); c.Peer != "10.0.0.9" || c.CursorSize != 77 {
		t.Errorf("the file holds %+v", c)
	}
	// Saving something else in the window must not count as a new address.
	w := open()
	if code, body := w.do("POST", "/save", `{"cursor_size":50}`, nil); code != 200 {
		t.Fatal(body)
	}
	if c := <-applied; c.Peer != "10.0.0.9" || len(restarts) != 0 {
		t.Errorf("applied %+v", c)
	}
	s.path = filepath.Join(t.TempDir(), "nema", "config.json")
	s.learn("10.0.0.10") // must not panic or make a file
}

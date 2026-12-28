package main

import (
	"context"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crossshare/internal/win"
)

// TestBench measures how smooth the local person's cursor stays while the
// remote person works on the same desktop, and how much network that takes.
// Run it with CROSSSHARE_BENCH=1, or with part of a scenario's name. It moves the mouse and types in its own windows.

// meter is a TCP relay that counts what passes from the remote person.
type meter struct{ bytes, packets atomic.Int64 }

func (m *meter) relay(t *testing.T, to string) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			d, err := net.Dial("tcp", to)
			if err != nil {
				c.Close()
				continue
			}
			go func() { io.Copy(c, d); c.Close() }()
			go func() {
				b := make([]byte, 64<<10)
				for {
					n, err := c.Read(b)
					if err != nil {
						d.Close()
						return
					}
					m.bytes.Add(int64(n))
					m.packets.Add(1)
					d.Write(b[:n])
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func burn() {
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); {
	}
}

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	slices.Sort(d)
	return d[min(int(float64(len(d))*p), len(d)-1)].Round(10 * time.Microsecond)
}

func TestBench(t *testing.T) {
	if os.Getenv("CROSSSHARE_BENCH") == "" {
		t.Skip("set CROSSSHARE_BENCH=1 to run")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	winA, winB := openWindow(t, "CSTestA"), openWindow(t, "CSTestB")
	cfg := config{Port: 23999, PeerSide: "right", Key: "desktop-test-key-123", CursorColor: "#ff5a1f", MyColor: "#2f9bff", PrefetchMB: 100, EdgePush: 50, bind: "127.0.0.1"}
	n, err := startNode(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	defer n.stop()
	var m meter
	r := &remotePerson{l: newTestLink(t, cfg.Key)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer r.l.stop()
	go r.l.dial(ctx, m.relay(t, "127.0.0.1:23999"))
	if !eventually(5*time.Second, func() bool { return r.l.session() != nil && n.link.session() != nil }) {
		t.Fatal("no connection")
	}
	start := win.CursorPos()
	me := localPerson{n.arb}
	defer me.move(start)
	b := win.VirtualScreen()
	r.l.input(frame{msgEnter, encodeY(0.5)})
	r.pos = win.Point{X: b.Right - 1, Y: b.Top + int32(decodeY(encodeY(0.5))*float64(b.Bottom-b.Top))}
	me.move(winA.point("Edit"))
	click(me)
	time.Sleep(150 * time.Millisecond)
	r.move(winB.point("Edit"))
	click(r)
	time.Sleep(200 * time.Millisecond)

	const length = 4 * time.Second
	every := func(stop <-chan struct{}, d time.Duration, f func(i int)) {
		next := time.Now()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			f(i)
			next = next.Add(d)
			time.Sleep(time.Until(next))
		}
	}
	circle := func(i int) { // a 1000 Hz mouse
		a := float64(i) / 80
		r.input(event{kind: evMove, dx: int32(math.Round(4 * math.Cos(a))), dy: int32(math.Round(4 * math.Sin(a)))})
	}
	scenarios := []struct {
		name string
		load bool
		run  func(stop <-chan struct{})
	}{
		{"remote still", false, func(stop <-chan struct{}) { <-stop }},
		{"remote moves (1000 Hz)", false, func(stop <-chan struct{}) { every(stop, time.Millisecond, circle) }},
		{"remote scrolls", false, func(stop <-chan struct{}) {
			every(stop, 30*time.Millisecond, func(int) { r.input(event{kind: evWheel, wheel: 120}) })
		}},
		{"remote clicks", false, func(stop <-chan struct{}) { every(stop, 250*time.Millisecond, func(int) { click(r) }) }},
		{"remote types", false, func(stop <-chan struct{}) { typeUntil(stop, r) }},
		{"load + remote moves", true, func(stop <-chan struct{}) { every(stop, time.Millisecond, circle) }},
		{"load + remote types", true, func(stop <-chan struct{}) { typeUntil(stop, r) }},
	}
	t.Logf("%-24s %8s %8s %8s | %6s %6s %9s | %8s %6s", "scenario", "lag p50", "p99", "max", "jumps", "warps", "away", "kbit/s", "pkt/s")
	for _, s := range scenarios {
		if only := os.Getenv("CROSSSHARE_BENCH"); only != "1" && !strings.Contains(s.name, only) {
			continue
		}
		var burners []*exec.Cmd
		if s.load {
			for range runtime.NumCPU() {
				c := exec.Command(os.Args[0])
				c.Env = append(os.Environ(), "CROSSSHARE_BURN=1")
				if c.Start() == nil {
					burners = append(burners, c)
				}
			}
			time.Sleep(300 * time.Millisecond)
		}
		me.move(winA.point("Edit"))
		time.Sleep(100 * time.Millisecond)
		bytes, packets := m.bytes.Load(), m.packets.Load()
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() { s.run(stop); close(done) }()

		// Watches the real cursor: it should follow the local person, who is
		// moving all the time.
		var warps, awayFor atomic.Int64
		go func() {
			last, lastT := win.CursorPos(), time.Now()
			for {
				select {
				case <-stop:
					return
				default:
				}
				time.Sleep(time.Millisecond)
				c, now := win.CursorPos(), time.Now()
				if abs32(c.X-last.X)+abs32(c.Y-last.Y) > 100 {
					warps.Add(1)
				}
				if v := n.arb.view(); v.showLocal {
					awayFor.Add(int64(now.Sub(lastT)))
				}
				last, lastT = c, now
			}
		}()
		var lag []time.Duration
		jumps := 0
		t0, next := time.Now(), time.Now()
		for i := 0; time.Since(t0) < length; i++ {
			a := float64(i) / 20
			before := n.arb.view().localPos
			s0 := time.Now()
			me.nudge(int32(math.Round(4*math.Cos(a))), int32(math.Round(4*math.Sin(a))))
			lag = append(lag, time.Since(s0))
			after := n.arb.view().localPos
			if abs32(after.X-before.X)+abs32(after.Y-before.Y) > 60 {
				jumps++
			}
			next = next.Add(8 * time.Millisecond)
			time.Sleep(time.Until(next))
		}
		el := time.Since(t0).Seconds()
		close(stop)
		<-done
		by, pk := m.bytes.Load()-bytes, m.packets.Load()-packets
		for _, c := range burners {
			c.Process.Kill()
			c.Wait()
		}
		// 58 bytes of Ethernet, IP and TCP headers travel with every packet.
		t.Logf("%-24s %8v %8v %8v | %6d %6d %8.0f%% | %8.1f %6.0f", s.name, percentile(lag, .5), percentile(lag, .99), percentile(lag, 1),
			jumps, warps.Load(), float64(awayFor.Load())/1e7/el, float64(by+58*pk)*8/1000/el, float64(pk)/el)
		time.Sleep(500 * time.Millisecond)
	}
}

func typeUntil(stop <-chan struct{}, p typist) {
	for i := 0; ; i++ {
		select {
		case <-stop:
			return
		default:
			typeText(p, string(rune('0'+i%10)), 120*time.Millisecond)
		}
	}
}

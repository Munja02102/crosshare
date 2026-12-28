package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"crosshare/internal/win"
)

type config struct {
	Peer        string `json:"peer"`           // IP of the other computer; empty means only wait for it
	Port        int    `json:"port"`           // same on both
	PeerSide    string `json:"peer_side"`      // "right" or "left": where the other monitor is
	Key         string `json:"key"`            // same on both
	CursorColor string `json:"cursor_color"`   // the other person's cursor
	MyColor     string `json:"my_ghost_color"` // my cursor while the other person uses the real one
	PrefetchMB  int64  `json:"prefetch_mb"`    // copied files up to this size are sent right away
	EdgePush    int32  `json:"edge_push_px"`   // how far to push past the edge before crossing
	CursorSize  int32  `json:"cursor_size"`    // my cursor on the other computer, in pixels

	bind string // address to listen on; empty means all
}

func defaultConfig() config {
	return config{Port: 23000, PeerSide: "right", CursorColor: "#ff5a1f", MyColor: "#2f9bff", PrefetchMB: 100, EdgePush: 50, CursorSize: arrowSize}
}

// loadConfig reads the config, or makes one with a new key if there is none.
func loadConfig(path string) (c config, created bool, err error) {
	c, err = readConfig(path)
	if errors.Is(err, os.ErrNotExist) {
		c = defaultConfig()
		c.Key = rand.Text()
		return c, true, c.write(path)
	}
	return c, false, err
}

func readConfig(path string) (config, error) {
	c := defaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s nije ispravan JSON: %w", path, err)
	}
	return c, c.check()
}

// write replaces the file in one step, so a crash cannot leave half of it.
func (c config) write(path string) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (c config) check() error {
	switch {
	case c.Port < 1 || c.Port > 65535:
		return errors.New("port mora biti od 1 do 65535")
	case c.PeerSide != "left" && c.PeerSide != "right":
		return errors.New(`peer_side mora biti "left" ili "right"`)
	case c.EdgePush < 0 || c.EdgePush > 5000:
		return errors.New("edge_push_px mora biti od 0 do 5000")
	case c.CursorSize < minCursorSize || c.CursorSize > maxCursorSize:
		return fmt.Errorf("cursor_size mora biti od %d do %d", minCursorSize, maxCursorSize)
	case c.PrefetchMB < 0 || c.PrefetchMB > 1_000_000:
		return errors.New("prefetch_mb mora biti od 0 do 1000000")
	case strings.ContainsAny(c.Peer, " /\\"):
		return errors.New("peer mora biti samo IP adresa drugog računara")
	case len(c.Key) < 16:
		return errors.New("key mora imati bar 16 znakova")
	}
	for _, s := range []string{c.CursorColor, c.MyColor} {
		if _, err := parseColor(s); err != nil {
			return err
		}
	}
	return nil
}

func parseColor(s string) (c [3]byte, err error) {
	v, err := strconv.ParseUint(s[min(1, len(s)):], 16, 32)
	if len(s) != 7 || s[0] != '#' || err != nil {
		return c, fmt.Errorf("boja %q nije u obliku #rrggbb", s)
	}
	return [3]byte{byte(v >> 16), byte(v >> 8), byte(v)}, nil
}

// Files above the prefetch limit are not promised on the clipboard: programs
// peek at it without being asked to paste, and would freeze until everything
// arrived. The first Ctrl+V starts the download, and the files are put on the
// clipboard once they are here.
func (n *node) setBig(d *download) {
	n.bigMu.Lock()
	n.big = d
	n.bigMu.Unlock()
}

func (n *node) pasteBig() {
	n.bigMu.Lock()
	d := n.big
	first := d != nil && !n.bigAsked[d]
	if first {
		n.bigAsked = map[*download]bool{d: true}
	}
	n.bigMu.Unlock()
	if !first {
		return
	}
	log.Printf("preuzimam %d fajlova (%.0f MB), zvuk će javiti kad može Ctrl+V", d.Files, float64(d.Bytes)/1e6)
	win.Beep()
	n.files.begin(d)
	<-d.done
	n.bigMu.Lock()
	ready := d.err == nil && n.big == d
	if n.big == d {
		n.big = nil
	}
	n.bigMu.Unlock()
	if ready {
		n.clip.setFiles(d)
		win.Beep()
		log.Print("fajlovi su stigli, sada Ctrl+V")
	}
}

// node ties the parts together.
type node struct {
	arb    *arbiter
	over   *overlay
	link   *link
	clip   *clipboard
	files  *transfers
	ln     net.Listener
	cancel context.CancelFunc
	lockMS uint32
	temp   string

	prefetch   atomic.Int64 // MB
	cursorSize atomic.Int32 // mine, on the other computer

	bigMu    sync.Mutex
	big      *download
	bigAsked map[*download]bool

	statusMu sync.Mutex
	status   func(connected bool)
}

func startNode(cfg config, acceptTest bool) (*node, error) {
	tc, err := tlsConfig(cfg.Key)
	if err != nil {
		return nil, err
	}
	n := &node{link: &link{cfg: tc, me: identity{right: cfg.PeerSide == "right", hasPeer: cfg.Peer != ""}}}
	rand.Read(n.link.me.node[:])
	if n.temp, err = os.MkdirTemp("", "CrosShare-"); err != nil {
		return nil, err
	}
	if n.ln, err = net.Listen("tcp", net.JoinHostPort(cfg.bind, strconv.Itoa(cfg.Port))); err != nil {
		return nil, fmt.Errorf("port %d je zauzet ili nije dozvoljen: %w", cfg.Port, err)
	}
	win.PrioritizeProcess()
	n.lockMS = win.ForegroundLockTimeout()
	if n.lockMS == 0 { // left over from a run that was killed
		n.lockMS = 200000 // the Windows default
	}
	win.SetForegroundLockTimeout(0)

	a := newArbiter(n.link.me.right)
	n.arb = a
	a.edgePush = cfg.EdgePush
	a.send = func(e event) { n.link.input(frame{msgInput, encodeInput(e)}) }
	a.enter = func(y float64) { n.link.input(frame{msgEnter, encodeY(y)}) }
	a.leave = func(y float64) { n.link.input(frame{msgLeave, encodeY(y)}) }
	a.recall = func() {
		n.link.input(frame{typ: msgExit})
		go a.comeBack(0.5)
	}
	rc, _ := parseColor(cfg.CursorColor)
	lc, _ := parseColor(cfg.MyColor)
	n.over = startOverlay(a, rc, lc)
	a.redraw = n.over.redraw
	n.prefetch.Store(cfg.PrefetchMB)
	n.cursorSize.Store(cfg.CursorSize)

	n.files = newTransfers(n.temp, n.link.bulk)
	n.clip = startClipboard(
		func(p []clipPart) {
			n.setBig(nil)
			n.link.bulk(frame{msgClip, encodeClip(p)})
		},
		func(paths []string) {
			n.setBig(nil)
			if n.link.session() != nil {
				n.files.announce(paths)
			}
		},
		n.files.begin)
	a.paste = func() { go n.pasteBig() }

	n.link.onFrame = n.frame
	n.link.onUp = func(right bool) {
		a.mu.Lock()
		a.peerRight = right
		a.mu.Unlock()
		a.setConnected(true)
		n.sendLook()
		side := "levo"
		if right {
			side = "desno"
		}
		n.report(true)
		log.Printf("povezano, drugi računar je %s", side)
	}
	n.link.onDown = func() {
		a.setConnected(false)
		n.files.fail()
		n.report(false)
		log.Print("veza je prekinuta")
	}
	go a.run()
	if err := startHooks(a, acceptTest); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	go n.link.listen(n.ln)
	if cfg.Peer != "" {
		go n.link.dial(ctx, net.JoinHostPort(cfg.Peer, strconv.Itoa(cfg.Port)))
	}
	return n, nil
}

// apply takes over the settings that do not need a new connection.
func (n *node) apply(c config) {
	n.arb.mu.Lock()
	n.arb.edgePush = c.EdgePush
	n.arb.mu.Unlock()
	n.prefetch.Store(c.PrefetchMB)
	rc, _ := parseColor(c.CursorColor)
	lc, _ := parseColor(c.MyColor)
	n.over.change(func(k *look) { k.remote, k.local = rc, lc })
	n.cursorSize.Store(c.CursorSize)
	n.sendLook()
}

func (n *node) sendLook() {
	n.link.input(frame{msgLook, binary.BigEndian.AppendUint16(nil, uint16(n.cursorSize.Load()))})
}

// onStatus reports the connection now and whenever it changes.
func (n *node) onStatus(f func(connected bool)) {
	n.statusMu.Lock()
	defer n.statusMu.Unlock()
	n.status = f
	f(n.link.session() != nil)
}

func (n *node) report(connected bool) {
	n.statusMu.Lock()
	defer n.statusMu.Unlock()
	if n.status != nil {
		n.status(connected)
	}
}

func (n *node) frame(f frame) {
	switch f.typ {
	case msgInput:
		if validInput(f.body) {
			n.arb.remoteInput(decodeInput(f.body))
		}
	case msgEnter:
		n.arb.remoteEnter(decodeY(f.body))
	case msgLeave:
		n.arb.comeBack(decodeY(f.body))
	case msgExit:
		n.arb.mu.Lock()
		if n.arb.present {
			n.arb.dropRemote()
		}
		n.arb.mu.Unlock()
	case msgLook:
		if len(f.body) >= 2 {
			size := min(max(int32(binary.BigEndian.Uint16(f.body)), minCursorSize), maxCursorSize)
			n.over.change(func(k *look) { k.remoteSize = size })
		}
	case msgClip:
		if p, err := decodeClip(f.body); err == nil && len(p) > 0 {
			n.setBig(nil)
			n.clip.setParts(p)
		}
	case msgOffer:
		d, err := n.files.offered(f.body)
		if err != nil {
			log.Printf("ponuđeni fajlovi nisu prihvaćeni: %v", err)
			return
		}
		if d.Bytes > n.prefetch.Load()<<20 {
			n.clip.setParts([]clipPart{}) // the old content must not be pasted instead
			n.setBig(d)
			return
		}
		n.setBig(nil)
		n.clip.setFiles(d)
		n.files.begin(d)
	case msgFetch, msgFile, msgData, msgEnd:
		n.files.frame(f)
	}
}

func (n *node) stop() {
	n.cancel()
	n.ln.Close()
	n.link.stop()
	n.arb.stop()
	win.SetForegroundLockTimeout(n.lockMS)
	os.RemoveAll(n.temp)
}

func configPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(filepath.Dir(exe), "config.json")
}

func localIPs() (out []string) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsPrivate() {
			out = append(out, ip.IP.String())
		}
	}
	return out
}

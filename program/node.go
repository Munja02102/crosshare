package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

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
	Name        string `json:"name"`           // who I am; empty means the name of the computer
	ShowNames   bool   `json:"show_names"`     // the other person's name next to their cursor
	StayInGames bool   `json:"stay_in_games"`  // no crossing while a program covers the whole screen
	Discover    bool   `json:"discover"`       // look for the other computer on the network

	ShareWindows bool `json:"share_windows"` // windows can be dragged to the other computer

	AutoUpdate  bool `json:"auto_update"`  // take over newer versions when nobody uses the computer
	ClipHistory bool `json:"clip_history"` // keep what has been copied lately

	OnlineUpdates bool `json:"online_updates"` // look for them on GitHub too

	bind string // address to listen on; empty means all
}

func defaultConfig() config {
	return config{Port: 23000, PeerSide: "right", CursorColor: "#ff5a1f", MyColor: "#2f9bff", PrefetchMB: 100, EdgePush: 50, CursorSize: arrowSize, ShowNames: true, Discover: true, ShareWindows: true, OnlineUpdates: true, ClipHistory: true}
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
	case !c.nameOK():
		return fmt.Errorf("name može imati najviše %d znakova", maxName)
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

const maxName = 24

func (c config) nameOK() bool {
	return utf8.RuneCountInString(c.Name) <= maxName && !strings.ContainsFunc(c.Name, unicode.IsControl)
}

func (c config) name() string {
	if c.Name != "" {
		return c.Name
	}
	h, _ := os.Hostname()
	return string([]rune(h)[:min(len([]rune(h)), maxName)])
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
	ln     net.Listener // nil if Windows does not give us the port
	cancel context.CancelFunc
	lockMS uint32
	temp   string

	drag *dragger
	wins *mirrors
	find *finder // nil if the network does not allow it
	up   *updater
	past history           // what has been copied
	say  func(text string) // shows a short message on this screen
	list func(u user)      // shows what has been copied

	discover   atomic.Bool
	autoUpdate atomic.Bool
	paused     atomic.Bool
	odd        atomic.Bool          // the other computer is there, with a different protocol
	learned    func(address string) // the other computer has a new address

	prefetch atomic.Int64 // MB
	lookMu   sync.Mutex
	mine     config // how I look on the other computer
	guest    guest

	bigMu    sync.Mutex
	big      *download
	bigAsked map[*download]bool

	warned bool // about a window with more rights; only watchUpdates uses it

	statusMu sync.Mutex
	status   func(connected bool)
}

// guest is what the other computer has told about itself.
type guest struct {
	Name   string    `json:"name"`
	Screen win.Point `json:"screen"`
}

func startNode(cfg config, acceptTest bool, learned func(address string)) (*node, error) {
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
		// One direction is enough, so this computer can still connect to the other.
		log.Printf("port %d je zauzet ili nije dozvoljen, pa drugi računar ne može da pozove ovaj, nego samo ovaj njega: %v", cfg.Port, err)
	}
	win.PrioritizeProcess()
	n.lockMS = win.ForegroundLockTimeout()
	if n.lockMS == 0 && !acceptTest { // left over from a run that was killed; during a test the real program may be running
		n.lockMS = 200000 // the Windows default
	}
	if !win.SetForegroundLockTimeout(0) {
		log.Print("Windows nije dozvolio brže prebacivanje između prozora, pa će kucanje u isto vreme biti sporije")
	}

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
	a.point = func(on bool) {
		b := byte(0)
		if on {
			b = 1
		}
		n.link.input(frame{msgSee, []byte{b}})
	}
	n.prefetch.Store(cfg.PrefetchMB)
	n.mine = cfg
	n.learned = learned
	n.discover.Store(cfg.Discover)
	n.autoUpdate.Store(cfg.AutoUpdate)
	exe, _ := os.Executable()
	n.up = newUpdater(exe, n.link.program)
	if !acceptTest { // the tests stay off the internet
		if n.up.net, err = newOnline(onlineHome, cfg.Key); err != nil {
			return nil, err
		}
	}
	n.up.setOnline(cfg.OnlineUpdates)
	n.over.change(func(k *look) { k.names = cfg.ShowNames })
	a.stayInGames = cfg.StayInGames
	n.files = newTransfers(n.temp, n.link.bulk)
	n.clip = startClipboard(
		func(p []clipPart) {
			n.setBig(nil)
			n.past.add(p, true)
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
	n.drag = startDragger(n.carryAway, func(b []byte) { n.files.reading(b); n.link.bulk(frame{msgRead, b}) }, a.carryDone)
	n.wins = newMirrors(a, n.link, func() (string, [3]byte) {
		n.lookMu.Lock()
		defer n.lookMu.Unlock()
		c, _ := parseColor(n.mine.CursorColor)
		return n.guest.Name, c
	})
	n.wins.on = cfg.ShareWindows
	a.catch = func(p win.Point) {
		if !n.wins.push(p) {
			n.drag.catch(p)
		}
	}
	a.bring = func(serial uint32) { n.link.input(frame{msgDrag, tagged(serial, nil)}) }
	a.settle = n.drag.settle
	a.unhand = func() { n.drag.ask(dragCancel, nil, dragStopped) }
	n.past.allow(cfg.ClipHistory)
	n.say, n.list = func(string) {}, func(user) {}
	a.hot = n.hot
	a.hotFar = func(vk uint16) { n.link.input(frame{msgHot, []byte{byte(vk)}}) }
	n.link.onFrame = n.frame
	n.link.onUp = func(right bool) {
		a.mu.Lock()
		a.peerRight = right
		a.mu.Unlock()
		a.setConnected(true)
		n.sendLook()
		n.sendPause()
		n.wins.connected()
		n.up.connected()
		side := "levo"
		if right {
			side = "desno"
		}
		n.report(true)
		log.Printf("povezano, drugi računar je %s", side)
	}
	n.link.onDown = func() {
		a.setConnected(false)
		n.wins.disconnected()
		n.files.fail()
		n.drag.send(dragFail, nil)
		n.up.disconnected()
		n.report(false)
		log.Print("veza je prekinuta")
	}
	n.link.onOdd = func(on bool) {
		n.odd.Store(on)
		if on {
			log.Print("drugi računar ima drugačiju verziju programa, pa mogu samo da razmene program")
			n.up.connected()
		} else {
			n.up.disconnected()
		}
	}
	go a.run()
	if err := startHooks(a, acceptTest); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	if n.ln != nil {
		go n.link.listen(n.ln)
	}
	go n.watchUpdates(ctx)
	n.link.reached = n.reached
	if cfg.Peer != "" {
		go n.link.dial(ctx, net.JoinHostPort(cfg.Peer, strconv.Itoa(cfg.Port)))
	}
	n.find, err = startFinder(ctx, cfg.Key, n.link.me.node, cfg.bind, cfg.Port, func() bool { return n.discover.Load() && !n.link.busy() })
	if err != nil {
		log.Printf("drugi računar neću moći sam da nađem: %v", err)
	} else {
		go n.link.dialAny(ctx, func() []string {
			// The address from the config is being tried already.
			return slices.DeleteFunc(n.find.found(), func(a string) bool { return a == net.JoinHostPort(cfg.Peer, strconv.Itoa(cfg.Port)) })
		})
	}
	return n, nil
}

// reached notes an address at which the other computer answered, so that it
// works next time even where computers cannot find each other.
func (n *node) reached(address string) {
	host, _, err := net.SplitHostPort(address)
	if err == nil && n.learned != nil {
		n.learned(host)
	}
}

// watchUpdates looks for new versions, and takes them over by itself if that is
// allowed and would not disturb anybody.
func (n *node) watchUpdates(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n.warnStronger()
		n.up.look()
		n.up.tell()
		n.up.lookOnline()
		if s := n.up.state(); n.autoUpdate.Load() && s.State == "offer" && s.Failed == "" && n.idle() {
			n.up.accept()
		}
	}
}

// warnStronger says once why the other person cannot work in a window that runs
// as administrator while this program does not.
func (n *node) warnStronger() {
	if !n.warned && n.link.session() != nil && win.Stronger(win.Foreground()) {
		n.warned = true
		log.Print("prozor koji je sada napred radi kao administrator, a CrosShare ne, pa drugi u njemu ne može da klikće i kuca, a miš iz njega ne prelazi preko ivice")
		n.say("Ovaj prozor radi kao administrator. Dok je napred, miš ne prelazi na drugi ekran.")
	}
}

// peerRight says where the other monitor is, as both computers have agreed.
func (n *node) peerRight() bool {
	n.arb.mu.Lock()
	defer n.arb.mu.Unlock()
	return n.arb.peerRight
}

// idle reports whether a short break in the connection would go unnoticed.
func (n *node) idle() bool {
	if len(n.files.active()) > 0 || n.wins.busy() {
		return false
	}
	a := n.arb
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.away && !a.present && time.Since(a.p[local].lastMove) > time.Minute && time.Since(a.p[local].lastKey) > time.Minute
}

// setPaused stops people from crossing, or allows it again.
func (n *node) setPaused(on bool) {
	if n.paused.Swap(on) == on {
		return
	}
	n.arb.setPaused(on)
	n.sendPause()
	if on {
		log.Print("pauza: miševi ne prelaze, a kopiranje i dalje radi")
	} else {
		log.Print("pauza je završena")
	}
	n.report(n.link.session() != nil)
}

func (n *node) sendPause() {
	b := byte(0)
	if n.paused.Load() {
		b = 1
	}
	n.link.input(frame{msgPause, []byte{b}})
}

// apply takes over the settings that do not need a new connection.
func (n *node) apply(c config) {
	n.arb.mu.Lock()
	n.arb.edgePush, n.arb.stayInGames = c.EdgePush, c.StayInGames
	n.arb.mu.Unlock()
	n.prefetch.Store(c.PrefetchMB)
	n.discover.Store(c.Discover)
	n.autoUpdate.Store(c.AutoUpdate)
	n.up.setOnline(c.OnlineUpdates)
	rc, _ := parseColor(c.CursorColor)
	lc, _ := parseColor(c.MyColor)
	n.over.change(func(k *look) { k.remote, k.local = rc, lc })
	n.over.change(func(k *look) { k.names = c.ShowNames })
	n.lookMu.Lock()
	n.mine = c
	n.lookMu.Unlock()
	n.wins.allow(c.ShareWindows)
	n.past.allow(c.ClipHistory)
	n.sendLook()
}

// sendLook tells the other computer how to show me: the size of the cursor,
// then the size of this desktop and the name, which older versions ignore.
func (n *node) sendLook() {
	n.lookMu.Lock()
	c := n.mine
	n.lookMu.Unlock()
	s := win.VirtualScreen()
	b := binary.BigEndian.AppendUint16(nil, uint16(c.CursorSize))
	b = binary.BigEndian.AppendUint16(b, uint16(min(s.Right-s.Left, 65535)))
	b = binary.BigEndian.AppendUint16(b, uint16(min(s.Bottom-s.Top, 65535)))
	n.link.input(frame{msgLook, append(b, c.name()...)})
}

func (n *node) looks(b []byte) {
	if len(b) < 2 {
		return
	}
	size := min(max(int32(binary.BigEndian.Uint16(b)), minCursorSize), maxCursorSize)
	var g guest
	if len(b) >= 6 {
		g.Screen = win.Point{X: int32(binary.BigEndian.Uint16(b[2:])), Y: int32(binary.BigEndian.Uint16(b[4:]))}
		if name := string(b[6:]); (config{Name: name}).nameOK() && utf8.ValidString(name) {
			g.Name = name
		}
	}
	n.lookMu.Lock()
	n.guest = g
	n.lookMu.Unlock()
	if n.arb != nil {
		n.arb.mu.Lock()
		n.arb.farScreen = g.Screen
		n.arb.mu.Unlock()
	}
	n.over.change(func(k *look) { k.remoteSize, k.name = size, g.Name })
}

// live describes the moment for the settings window.
func (n *node) live() (v live) {
	v.Connected = n.link.session() != nil
	v.Delay = math.Round(float64(n.link.delay.Load())/1e5) / 10
	n.lookMu.Lock()
	v.Guest = n.guest.Name
	n.lookMu.Unlock()
	v.Files = n.files.active()
	v.Windows = n.wins.list()
	v.Copied = n.past.version()
	v.Paused, v.Odd, v.Update = n.paused.Load(), n.odd.Load(), n.up.state()
	place := func(p win.Point, r win.Rect) [2]float64 {
		part := func(at, from, to int32) float64 {
			return math.Round(float64(at-from)/float64(max(to-from-1, 1))*1000) / 1000
		}
		return [2]float64{part(p.X, r.Left, r.Right), part(p.Y, r.Top, r.Bottom)}
	}
	a, b := n.arb, win.VirtualScreen()
	a.mu.Lock()
	defer a.mu.Unlock()
	v.Away, v.Present, v.FarPaused = a.away, a.present, a.farPaused
	for u := range a.see {
		v.See[u] = a.see[u].on && time.Since(a.see[u].at) < seeLimit
	}
	v.Them = place(a.p[remote].pos, b)
	switch {
	case a.away:
		v.Me = place(a.far, win.Rect{Right: a.farScreen.X, Bottom: a.farScreen.Y})
	case a.cursorOwner == local:
		v.Me = place(win.CursorPos(), b)
	default:
		v.Me = place(a.p[local].pos, b)
	}
	return v
}

// ---- files dragged over the edge ----

// carryAway runs when the helper has found files under the cursor at the edge.
func (n *node) carryAway(paths []string) {
	id := n.files.newID()
	took := false
	if !n.arb.carryAway(id,
		func() { took = n.drag.take() },
		func() {
			if took {
				n.drag.wait(dragDropped, time.Second)
			}
		}) {
		n.drag.send(dragHide, nil)
		return
	}
	n.files.announceDrag(id, paths)
}

// carried runs when the other person's files are known. Small ones are fetched
// before the drag goes on, because every program takes files that are on this
// computer. Large ones are read while they are being copied to their place.
func (n *node) carried(d *download) {
	// The two connections are separate, so this may be ahead of the person.
	for wait := time.Now().Add(2 * time.Second); !n.arb.carries(d.ID); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(wait) {
			return
		}
	}
	if d.Files == 0 && len(d.Names) == 0 {
		n.arb.carryLost(d.ID)
		return
	}
	n.arb.labelCarry(d.ID, describeFiles(d.Files, d.Bytes))
	order := grabOrder{Offer: d.ID}
	if d.Bytes > n.prefetch.Load()<<20 {
		if len(d.Tree) == 0 {
			log.Print("previše fajlova za prevlačenje; stavljam ih na clipboard, pa ih pastuj sa Ctrl+V")
			n.arb.carryLost(d.ID)
			n.setBig(d)
			go n.pasteBig()
			return
		}
		order.Items = d.Tree
	} else {
		n.files.begin(d)
		<-d.done
		if d.err != nil {
			n.arb.carryLost(d.ID)
			return
		}
		order.Files = d.paths()
	}
	n.arb.carryReady(d.ID, func(at win.Point, press func()) bool {
		order.X, order.Y = at.X, at.Y
		b, _ := json.Marshal(order)
		n.drag.forget(dragMoving)
		if !n.drag.ask(dragGrab, b, dragReady) {
			return false
		}
		press()
		return n.drag.wait(dragMoving, 700*time.Millisecond)
	})
}

// hot does what a shortcut asks for, for a person who is on this computer.
func (n *node) hot(u user, vk uint16) {
	switch vk {
	case hotSend:
		n.sendOn(u)
	case hotWindow:
		if n.link.session() == nil {
			n.say("Drugi računar nije povezan")
			return
		}
		n.say(n.wins.toss(u, n.arb.windowOf(u)))
	case hotCopied:
		n.list(u)
	}
}

// reuse puts something from the list on both clipboards, and then runs then.
func (n *node) reuse(id uint32, then func()) bool {
	c, ok := n.past.get(id)
	if !ok {
		return false
	}
	n.setBig(nil)
	n.past.add(c.parts, c.mine)
	n.clip.setPartsThen(c.parts, then)
	go n.link.bulk(frame{msgClip, encodeClip(c.parts)})
	return true
}

// paste presses Ctrl+V for a person, once they have let go of the shortcut.
func (n *node) pasteFor(u user) {
	for end := time.Now().Add(time.Second); !n.arb.handsFree(u) && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	n.arb.typeKeys(u, event{vk: 0xA2, scan: 0x1D}, event{vk: 'V', scan: 0x2F})
}

func describeCount(files int) string {
	s, _, _ := strings.Cut(describeFiles(files, 0), ",")
	return s
}

func describeFiles(files int, bytes int64) string {
	word := "fajlova"
	switch {
	case files%10 == 1 && files%100 != 11:
		word = "fajl"
	case files%10 >= 2 && files%10 <= 4 && (files%100 < 12 || files%100 > 14):
		word = "fajla"
	}
	switch {
	case bytes >= 1e9:
		return strings.Replace(fmt.Sprintf("%d %s, %.1f GB", files, word, float64(bytes)/1e9), ".", ",", 1)
	case bytes >= 1e6:
		return fmt.Sprintf("%d %s, %d MB", files, word, bytes/1e6)
	}
	return fmt.Sprintf("%d %s, %d KB", files, word, (bytes+999)/1000)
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
		n.looks(f.body)
	case msgDrag:
		if len(f.body) == 4 {
			n.arb.remoteCarries(binary.BigEndian.Uint32(f.body))
		}
	case msgPause:
		if len(f.body) > 0 {
			n.arb.mu.Lock()
			n.arb.farPaused = f.body[0] != 0
			n.arb.mu.Unlock()
		}
	case msgSee:
		n.arb.remoteSee(len(f.body) > 0 && f.body[0] != 0)
	case msgHot:
		n.arb.mu.Lock()
		here := n.arb.present
		n.arb.mu.Unlock()
		if here && len(f.body) == 1 {
			go n.hot(remote, uint16(f.body[0]))
		}
	case msgOpen:
		go n.openPage(f.body)
	case msgWindows:
		n.wins.otherIsAble(len(f.body) > 0 && f.body[0] != 0)
	case msgWindow:
		n.wins.received(f.body)
	case msgWindowIn:
		n.wins.input(f.body)
	case msgVersion, msgProgramAsk, msgProgram:
		n.up.frame(f)
	case msgRead:
		go n.files.serveRead(f.body)
	case msgChunk:
		n.files.received(f.body)
		n.drag.send(dragData, f.body)
	case msgClip:
		if p, err := decodeClip(f.body); err == nil && len(p) > 0 {
			n.setBig(nil)
			n.past.add(p, false)
			n.clip.setParts(p)
		}
	case msgOffer:
		d, err := n.files.offered(f.body)
		if err != nil {
			log.Printf("ponuđeni fajlovi nisu prihvaćeni: %v", err)
			return
		}
		if d.Drag {
			go n.carried(d)
			return
		}
		if d.Open {
			go n.openFiles(d)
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
	if n.ln != nil {
		n.ln.Close()
	}
	n.link.stop()
	n.arb.stop()
	n.wins.disconnected()
	n.drag.close()
	win.SetForegroundLockTimeout(n.lockMS)
	os.RemoveAll(n.temp)
}

func configPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "config.json"
	}
	own, err := os.UserCacheDir()
	if err != nil {
		return filepath.Join(filepath.Dir(exe), "config.json")
	}
	return configIn(filepath.Dir(exe), filepath.Join(own, "CrosShare"))
}

// configIn keeps the config next to the program. Where only an administrator may
// write, such as in Program Files, it goes to the person's own folder instead,
// together with what the config next to the program already says.
func configIn(beside, own string) string {
	here, there := filepath.Join(beside, "config.json"), filepath.Join(own, "config.json")
	if writable(beside) || os.MkdirAll(own, 0o700) != nil {
		return here
	}
	if _, err := os.Stat(there); errors.Is(err, os.ErrNotExist) {
		if b, err := os.ReadFile(here); err == nil && os.WriteFile(there, b, 0o600) != nil {
			return here
		}
	}
	return there
}

func writable(folder string) bool {
	f, err := os.CreateTemp(folder, "crosshare-*.tmp")
	if err != nil {
		return false
	}
	f.Close()
	return os.Remove(f.Name()) == nil
}

func localIPs() (out []string) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		// A network of one address is a VPN, where the other computer is not.
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsPrivate() && !slices.Equal(ip.Mask, net.CIDRMask(32, 32)) {
			out = append(out, ip.IP.String())
		}
	}
	return out
}

// CrosShare lets two people move their mouse and keyboard between two Windows
// computers on the same network, and work on one of them at the same time.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"crosshare/internal/win"
)

func main() {
	path := flag.String("config", configPath(), "putanja do config.json")
	viewer := flag.Bool("viewer", false, "samo prikazuje poruke; program ga sam pokreće")
	restarted := flag.Bool("restarted", false, "čeka da se prethodni primerak ugasi; program ga sam koristi")
	helper := flag.Bool("drag", false, "pomaže pri prevlačenju fajlova; program ga sam pokreće")
	mirror := flag.Bool("mirror", false, "prikazuje prozore na drugom računaru; program ga sam pokreće")
	reopen := flag.Bool("settings", false, "odmah otvara podešavanja")
	version := flag.Bool("version", false, "ispisuje verziju; program tako proverava novu verziju")
	news := flag.Bool("news", false, "odmah otvara prozor sa verzijama")
	describe := flag.String("describe", "", "upisuje opis ove verzije u fajl; koristi ga tools/release.ps1")
	guarded := flag.Int("guard", 0, "čuva novu verziju prvi minut; program ga sam koristi")
	took := flag.String("took", "", "koju verziju čuva")
	sign := flag.String("sign", "", "upisuje potpisan opis ove verzije za GitHub; koristi ga tools/release.ps1")
	flag.Parse()
	if *sign != "" {
		if err := signTo(*sign, *path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *describe != "" {
		if err := describeTo(*describe); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *version {
		fmt.Println(buildTime())
		return
	}
	if *guarded != 0 {
		runGuard(*guarded, *took, *path)
		return
	}
	if *helper {
		runDragHelper(os.Stdin, os.Stdout)
		return
	}
	if *mirror {
		runMirrorHelper(os.Stdin, os.Stdout)
		return
	}
	if *viewer {
		runViewer()
		return
	}
	stop := make(chan os.Signal, 1)
	quit := func() {
		select {
		case stop <- os.Interrupt:
		default:
		}
	}
	con := &console{stop: quit}
	log.SetOutput(con)
	log.SetFlags(log.Ltime)
	// Without a window a crash would leave no trace.
	if f, err := os.Create(crashFile()); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close()
	}

	win.DPIAware()
	if !onlyInstance(`Local\CrosShare`, *restarted) {
		fatal("CrosShare je već pokrenut. Ikona je pored sata.")
	}
	cfg, created, err := loadConfig(*path)
	if err != nil {
		fatal(err.Error())
	}
	exe, err := os.Executable() // still this name after an update has renamed the file
	if err != nil {
		fatal(err.Error())
	}
	auto, err := newAutostart(*path)
	if err != nil {
		fatal(err.Error())
	}
	set := &settings{path: *path, cfg: cfg, launch: openPage, auto: auto}
	n, err := startNode(cfg, false, set.learn)
	if err != nil {
		fatal(err.Error())
	}
	color, _ := parseColor(cfg.CursorColor)
	var again, updated atomic.Bool
	set.live, set.pause, set.update, set.takeBack = n.live, n.setPaused, n.up, n.wins.callBack
	set.past, set.reuse = &n.past, func(id uint32) bool { return n.reuse(id, nil) }
	show := func(page string) {
		if err := set.open(page); err != nil {
			log.Printf("prozor nije mogao da se otvori: %v", err)
		}
	}
	mine := n.up.versions().Mine
	notes := startToast()
	copies := startCopiedList(n.arb, &n.past, func(u user, id uint32) { n.reuse(id, func() { n.pasteFor(u) }) }, func() (string, [3]byte, [3]byte) {
		c := set.now()
		my, _ := parseColor(c.MyColor)
		their, _ := parseColor(c.CursorColor)
		return n.live().Guest, my, their
	})
	n.say, n.list = notes.show, copies.toggle
	if n.ln == nil {
		n.say(fmt.Sprintf("Port %d je zauzet. Povezivanje radi samo ako drugi računar može da se pozove.", cfg.Port))
	}
	pane := startPanel(func() panelState {
		c := set.now()
		my, _ := parseColor(c.MyColor)
		their, _ := parseColor(c.CursorColor)
		return panelState{live: n.live(), Name: c.name(), Version: mine, My: my, Their: their, PeerRight: n.peerRight()}
	}, panelActions{
		versions: func() { go show("/verzije") },
		settings: func() { go show("/") },
		copied:   func() { n.list(local) },
		console:  func() { go con.open() },
		stop:     quit,
		pause:    n.setPaused,
	})
	t := startTray(color, trayActions{
		panel: pane.show,
		console: func() {
			if err := con.open(); err != nil {
				log.Printf("konzola nije mogla da se otvori: %v", err)
			}
		},
		settings: func() { go show("/") },
		versions: func() { go show("/verzije") },
		pause:    n.setPaused,
		stop:     quit,
	})
	n.up.ready(t.offer, func() { updated.Store(true); again.Store(true); quit() })
	set.apply = func(c config) {
		n.apply(c)
		color, _ := parseColor(c.CursorColor)
		t.setColor(color)
		log.Print("nova podešavanja su primenjena")
	}
	set.restart = func() { again.Store(true); quit() }
	if *reopen {
		go show("/")
	}
	if *news {
		go show("/verzije")
	}
	n.onStatus(func(connected bool) { t.set(connected, n.paused.Load()) })

	log.Printf("ovaj računar čeka vezu na portu %d (IP: %s)", cfg.Port, strings.Join(localIPs(), ", "))
	if cfg.Peer != "" {
		log.Printf("pokušavam i sam da se povežem na %s:%d", cfg.Peer, cfg.Port)
	}
	log.Print("Ctrl+Alt+Home vraća svakoga na svoj računar, a dok držiš Ctrl+Alt+A oko tvog miša idu krugovi")
	if created {
		fmt.Fprintf(con, `
Napravljen je %s
  1. kopiraj crosshare.exe i ovaj config.json na drugi računar (key mora biti isti)
  2. pokreni program na oba, pa se računari sami nađu
Ako se ne nađu, desni klik na ikonu pored sata, pa Podešavanja, pa Veza, i tamo
upiši IP adresu drugog računara (ovaj je %s).
`, *path, strings.Join(localIPs(), " ili "))
		con.open()
	}
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	t.icon.Remove()
	set.close()
	n.stop()
	con.close()
	if again.Load() {
		page := "-settings"
		if updated.Load() {
			page = "-news"
		}
		start := func() error {
			c := exec.Command(exe, "-restarted", page, "-config", *path)
			if err := c.Start(); err != nil || !updated.Load() {
				return err
			}
			startGuard(exe, *path, c.Process.Pid, n.up.took) // without it the update is as good as before
			return nil
		}
		err := start()
		if err != nil && updated.Load() {
			if err = undoUpdate(exe); err == nil {
				err = start()
			}
		}
		if err != nil {
			fatal("Sve je sačuvano, ali program nije mogao sam ponovo da se pokrene: " + err.Error())
		}
	}
}

// onlyInstance reports whether this is the only copy of the program. With wait,
// the previous copy gets time to finish.
func onlyInstance(name string, wait bool) bool {
	for end := time.Now().Add(10 * time.Second); !win.SingleInstance(name); time.Sleep(50 * time.Millisecond) {
		if !wait || time.Now().After(end) {
			return false
		}
	}
	return true
}

func fatal(s string) {
	win.ErrorBox("CrosShare", s)
	os.Exit(1)
}

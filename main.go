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
	"path/filepath"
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
	reopen := flag.Bool("settings", false, "odmah otvara podešavanja")
	flag.Parse()
	if *helper {
		runDragHelper(os.Stdin, os.Stdout)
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
	if f, err := os.Create(filepath.Join(os.TempDir(), "CrosShare-crash.txt")); err == nil {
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
	n, err := startNode(cfg, false)
	if err != nil {
		fatal(err.Error())
	}
	color, _ := parseColor(cfg.CursorColor)
	var again atomic.Bool
	auto, err := newAutostart(*path)
	if err != nil {
		fatal(err.Error())
	}
	set := &settings{path: *path, cfg: cfg, launch: openPage, live: n.live, auto: auto}
	t := startTray(color, func() {
		if err := con.open(); err != nil {
			log.Printf("konzola nije mogla da se otvori: %v", err)
		}
	}, func() {
		go func() {
			if err := set.open(); err != nil {
				log.Printf("podešavanja nisu mogla da se otvore: %v", err)
			}
		}()
	}, quit)
	set.apply = func(c config) {
		n.apply(c)
		color, _ := parseColor(c.CursorColor)
		t.setColor(color)
		log.Print("nova podešavanja su primenjena")
	}
	set.restart = func() { again.Store(true); quit() }
	if *reopen {
		go set.open()
	}
	n.onStatus(t.setConnected)

	log.Printf("ovaj računar čeka vezu na portu %d (IP: %s)", cfg.Port, strings.Join(localIPs(), ", "))
	if cfg.Peer != "" {
		log.Printf("pokušavam i sam da se povežem na %s:%d", cfg.Peer, cfg.Port)
	}
	log.Print("Ctrl+Alt+Home vraća svakoga na svoj računar")
	if created {
		fmt.Fprintf(con, `
Napravljen je %s
  1. kopiraj crosshare.exe i ovaj config.json na drugi računar (key mora biti isti)
  2. na svakom računaru u "peer" upiši IP adresu DRUGOG računara (ovaj je %s)
  3. "peer_side" kaže gde je drugi monitor: na jednom računaru "right", na drugom "left"
Najlakše je kroz podešavanja: desni klik na ikonu pored sata, pa Podešavanja.
Ako menjaš sam fajl, posle toga zaustavi program i ponovo ga pokreni.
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
		exe, err := os.Executable()
		if err == nil {
			err = exec.Command(exe, "-restarted", "-settings", "-config", *path).Start()
		}
		if err != nil {
			fatal("Podešavanja su sačuvana, ali program nije mogao sam ponovo da se pokrene: " + err.Error())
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

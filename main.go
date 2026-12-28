// CrossShare lets two people move their mouse and keyboard between two Windows
// computers on the same network, and work on one of them at the same time.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	"crossshare/internal/win"
)

func main() {
	path := flag.String("config", configPath(), "putanja do config.json")
	viewer := flag.Bool("viewer", false, "samo prikazuje poruke; program ga sam pokreće")
	flag.Parse()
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
	if f, err := os.Create(filepath.Join(os.TempDir(), "CrossShare-crash.txt")); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close()
	}

	win.DPIAware()
	if !win.SingleInstance(`Local\CrossShare`) {
		fatal("CrossShare je već pokrenut. Ikona je pored sata.")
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
	t := startTray(color, func() {
		if err := con.open(); err != nil {
			log.Printf("konzola nije mogla da se otvori: %v", err)
		}
	}, quit)
	n.onStatus(t.setConnected)

	log.Printf("ovaj računar čeka vezu na portu %d (IP: %s)", cfg.Port, strings.Join(localIPs(), ", "))
	if cfg.Peer != "" {
		log.Printf("pokušavam i sam da se povežem na %s:%d", cfg.Peer, cfg.Port)
	}
	log.Print("Ctrl+Alt+Home vraća svakoga na svoj računar")
	if created {
		fmt.Fprintf(con, `
Napravljen je %s
  1. kopiraj crossshare.exe i ovaj config.json na drugi računar (key mora biti isti)
  2. na svakom računaru u "peer" upiši IP adresu DRUGOG računara (ovaj je %s)
  3. "peer_side" kaže gde je drugi monitor: na jednom računaru "right", na drugom "left"
Zatim zaustavi program i ponovo ga pokreni na oba.
`, *path, strings.Join(localIPs(), " ili "))
		con.open()
	}
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	t.icon.Remove()
	n.stop()
	con.close()
}

func fatal(s string) {
	win.ErrorBox("CrossShare", s)
	os.Exit(1)
}

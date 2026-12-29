package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"crosshare/internal/win"
)

// "Send to the other screen": the page, the files or the folder that a person
// has in front of them is opened on the other computer. No picture travels, so
// it is as fast there as anything else.
//
// Looking and opening is done by the helper from drag.go, which has the rights
// of an ordinary program. What the other computer opens must not run as
// administrator just because this program does.

// openOrder is what the other computer, or the helper, should open.
type openOrder struct {
	Page string `json:",omitempty"`
	Path string `json:",omitempty"`
	Show bool   `json:",omitempty"` // only show where the file is
}

// sight is what the helper has found in a window.
type sight struct {
	Page  string   `json:",omitempty"`
	Files []string `json:",omitempty"`
	Kind  string   // browser, folder, or nothing that can be sent
}

// lookAt runs in the helper.
func lookAt(h win.HWND) (s sight) {
	switch {
	case win.IsBrowser(h):
		s.Kind, s.Page = "browser", win.PageAddress(h)
	case win.IsExplorer(h):
		s.Kind, s.Files = "folder", win.ChosenFiles(h)
	}
	return s
}

func open(o openOrder) {
	switch {
	case o.Page != "":
		if page, err := pageAddress(o.Page); err == nil {
			win.Launch(page)
		}
	case o.Show:
		win.Reveal(o.Path)
	case o.Path != "":
		if !win.Launch(o.Path) {
			win.Reveal(o.Path) // no program belongs to it
		}
	}
}

// pageAddress turns what a browser shows into a whole address, and refuses
// everything that is not a page on the web.
func pageAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, " \t\r\n\"<>") {
		return "", errors.New("u pregledaču nije otvorena stranica")
	}
	if !strings.Contains(s, "://") {
		host, _, _ := strings.Cut(s, "/")
		if name, port, ok := strings.Cut(host, ":"); ok {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return "", errors.New("ova stranica postoji samo u ovom pregledaču") // edge://, about:blank
			}
			host = name
		}
		scheme := "https://"
		if _, err := netip.ParseAddr(host); err == nil {
			scheme = "http://" // a router, or a printer
		} else if !strings.Contains(host, ".") && host != "localhost" {
			return "", errors.New("u pregledaču nije otvorena stranica")
		}
		s = scheme + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return "", errors.New("ova stranica postoji samo u ovom pregledaču")
	}
	if a, err := netip.ParseAddr(u.Hostname()); u.Hostname() == "localhost" || err == nil && a.IsLoopback() {
		return "", errors.New("ova stranica postoji samo na ovom računaru")
	}
	return u.String(), nil
}

// runsCode lists files that would do something by themselves. They are brought
// over, but starting them is left to the person.
var runsCode = []string{".exe", ".com", ".scr", ".pif", ".bat", ".cmd", ".ps1", ".psm1", ".vbs", ".vbe", ".js", ".jse", ".wsf", ".wsh", ".hta", ".msi", ".msp",
	".msix", ".appx", ".reg", ".lnk", ".url", ".jar", ".cpl", ".inf", ".chm", ".application", ".appref-ms", ".settingcontent-ms", ".iso", ".img", ".vhd", ".vhdx", ".library-ms", ".search-ms"}

func onlyShown(path string) bool {
	return slices.Contains(runsCode, strings.ToLower(filepath.Ext(strings.TrimRight(path, ". "))))
}

// sendOn opens on the other computer what person u has in front of them here.
func (n *node) sendOn(u user) {
	if n.link.session() == nil {
		n.say("Drugi računar nije povezan")
		return
	}
	s, ok := n.drag.look(n.arb.windowOf(u))
	switch {
	case !ok:
		n.say("Nije uspelo, probaj još jednom")
	case s.Kind == "browser":
		page, err := pageAddress(s.Page)
		if err != nil {
			n.say(upperFirst(err.Error()))
			return
		}
		b, _ := json.Marshal(openOrder{Page: page})
		n.link.input(frame{msgOpen, b})
		n.say("Stranica je otvorena kod drugog")
	case s.Kind == "folder" && len(s.Files) > 0:
		n.say("Šaljem " + nameFiles(s.Files))
		n.files.announceOpen(s.Files)
	case s.Kind == "folder":
		n.say("Prvo izaberi fajl ili folder")
	default:
		n.say("Pošalji stranicu, fajl ili folder. Prozor ide sa Ctrl+Alt+W")
	}
}

func upperFirst(s string) string {
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func nameFiles(paths []string) string {
	if len(paths) == 1 {
		return shorten(filepath.Base(paths[0]), 48)
	}
	return describeCount(len(paths))
}

// openPage opens a page the other person has sent.
func (n *node) openPage(b []byte) {
	var o openOrder
	if json.Unmarshal(b, &o) != nil {
		return
	}
	page, err := pageAddress(o.Page)
	if err != nil {
		log.Printf("stranica sa drugog računara nije otvorena: %v", err)
		return
	}
	u, _ := url.Parse(page)
	n.say("Stigla je stranica " + u.Hostname())
	n.drag.open(openOrder{Page: page})
}

// openFiles brings files the other person has sent and opens them. They stay in
// the folder for downloads, because people go on working in them.
func (n *node) openFiles(d *download) {
	if len(d.Names) == 0 {
		return
	}
	n.say("Stiže " + nameFiles(d.Names))
	n.files.begin(d)
	<-d.done
	if d.err != nil {
		n.say("Fajlovi nisu stigli")
		return
	}
	root := win.Downloads()
	if root == "" {
		log.Print("folder za preuzimanja nije nađen")
		return
	}
	root = filepath.Join(root, "CrosShare")
	kept, err := keepFiles(d.paths(), root)
	if err != nil {
		log.Printf("poslati fajlovi nisu sačuvani: %v", err)
		n.say("Fajlovi nisu sačuvani")
		return
	}
	o := openOrder{Path: kept[0]}
	if len(kept) > 1 || onlyShown(kept[0]) {
		o.Show = true
	}
	n.drag.open(o)
}

// keepFiles moves files into a folder, next to what is there already.
func keepFiles(paths []string, root string) (kept []string, err error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	for _, p := range paths {
		to := freePath(filepath.Join(root, filepath.Base(p)))
		if err := os.Rename(p, to); err != nil { // perhaps another disk
			if err := copyAll(p, to); err != nil {
				return nil, err
			}
		}
		now := time.Now() // so that it is on top of the folder
		os.Chtimes(to, now, now)
		kept = append(kept, to)
	}
	return kept, nil
}

func freePath(p string) string {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i, try := 2, p; ; i++ {
		if _, err := os.Lstat(try); errors.Is(err, os.ErrNotExist) {
			return try
		}
		try = base + " (" + strconv.Itoa(i) + ")" + ext
	}
}

func copyAll(from, to string) error {
	i, err := os.Stat(from)
	if err != nil {
		return err
	}
	if i.IsDir() {
		return os.CopyFS(to, os.DirFS(from))
	}
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return errors.Join(err, w.Close())
}

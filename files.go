package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Copied files are only announced to the other computer. Their contents travel
// when they are pasted, or right away if they are small.

type offer struct {
	ID    uint32
	Names []string // top-level names, in the order they were copied
	Files int
	Bytes int64
}

type fileInfo struct {
	Path string // relative, with forward slashes
	Dir  bool
	Mod  int64
}

type download struct {
	offer
	dir   string
	start sync.Once
	done  chan struct{}
	err   error
	file  *os.File
	mod   time.Time
	got   int64
	begun bool
}

func (d *download) paths() []string {
	var out []string
	for _, n := range d.Names {
		out = append(out, filepath.Join(d.dir, n))
	}
	return out
}

type transfers struct {
	send func(...frame) error
	root string

	mu      sync.Mutex
	nextID  uint32
	shared  map[uint32][]string // what the other computer may ask for
	order   []uint32
	loads   map[uint32]*download
	loadIDs []uint32
}

func newTransfers(root string, send func(...frame) error) *transfers {
	return &transfers{send: send, root: root, shared: map[uint32][]string{}, loads: map[uint32]*download{}}
}

// announce offers local files to the other computer.
func (t *transfers) announce(paths []string) {
	t.mu.Lock()
	t.nextID++
	o := offer{ID: t.nextID}
	t.mu.Unlock()
	var keep []string
	used := map[string]bool{}
	for _, p := range paths {
		n := filepath.Base(p)
		if !safeName(n) || used[strings.ToLower(n)] {
			log.Printf("preskačem %s", p)
			continue
		}
		used[strings.ToLower(n)] = true
		keep, o.Names = append(keep, p), append(o.Names, n)
		filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if i, err := d.Info(); err == nil {
					o.Files, o.Bytes = o.Files+1, o.Bytes+i.Size()
				}
			}
			return nil
		})
	}
	t.mu.Lock()
	if len(keep) == 0 || o.ID != t.nextID { // something newer was copied meanwhile
		t.mu.Unlock()
		return
	}
	t.shared[o.ID] = keep
	t.order = append(t.order, o.ID)
	if len(t.order) > 3 {
		delete(t.shared, t.order[0])
		t.order = t.order[1:]
	}
	t.mu.Unlock()
	b, _ := json.Marshal(o)
	t.send(frame{msgOffer, b})
}

func tagged(id uint32, b []byte) []byte { return append(binary.BigEndian.AppendUint32(nil, id), b...) }

// serve sends the files of one offer.
func (t *transfers) serve(id uint32) {
	t.mu.Lock()
	paths, ok := t.shared[id]
	t.mu.Unlock()
	err := errors.New("fajlovi više nisu dostupni")
	if ok {
		err = nil
		for _, p := range paths {
			if err = t.sendTree(id, p); err != nil {
				break
			}
		}
	}
	msg := ""
	if err != nil {
		msg = err.Error()
		log.Printf("slanje fajlova nije uspelo: %v", err)
	}
	t.send(frame{msgEnd, tagged(id, []byte(msg))})
}

func (t *transfers) sendTree(id uint32, top string) error {
	base := filepath.Dir(top)
	buf := make([]byte, 256<<10)
	return filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil // links and devices
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		in, err := d.Info()
		if err != nil {
			return err
		}
		h, _ := json.Marshal(fileInfo{filepath.ToSlash(rel), d.IsDir(), in.ModTime().UnixNano()})
		if err := t.send(frame{msgFile, tagged(id, h)}); err != nil || d.IsDir() {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		for {
			n, err := f.Read(buf)
			if n > 0 {
				if err := t.send(frame{msgData, tagged(id, buf[:n])}); err != nil {
					return err
				}
			}
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
}

func safeName(n string) bool {
	return n != "" && n != "." && filepath.IsLocal(n) && !strings.ContainsAny(n, `/\:`)
}

// offered registers what the other computer has copied.
func (t *transfers) offered(b []byte) (*download, error) {
	d := &download{done: make(chan struct{})}
	if err := json.Unmarshal(b, &d.offer); err != nil {
		return nil, err
	}
	for _, n := range d.Names {
		if !safeName(n) {
			return nil, fmt.Errorf("neispravno ime fajla %q", n)
		}
	}
	dir, err := os.MkdirTemp(t.root, "")
	if err != nil {
		return nil, err
	}
	d.dir = dir
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loads[d.ID] = d
	t.loadIDs = append(t.loadIDs, d.ID)
	if len(t.loadIDs) > 3 {
		old := t.loads[t.loadIDs[0]]
		select {
		case <-old.done:
			delete(t.loads, old.ID)
			t.loadIDs = t.loadIDs[1:]
			go os.RemoveAll(old.dir)
		default:
			if !old.begun { // nobody asked for it, and nobody can any more
				delete(t.loads, old.ID)
				t.loadIDs = t.loadIDs[1:]
				old.err = errors.New("kopirano je nešto novije")
				close(old.done)
				go os.RemoveAll(old.dir)
			}
		}
	}
	return d, nil
}

func (t *transfers) begin(d *download) {
	d.start.Do(func() {
		t.mu.Lock()
		d.begun = true
		t.mu.Unlock()
		if err := t.send(frame{msgFetch, tagged(d.ID, nil)}); err != nil {
			t.finish(d, err)
		}
	})
}

func (t *transfers) finish(d *download, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-d.done:
		return
	default:
	}
	if d.file != nil {
		d.closeFile()
	}
	d.err = err
	close(d.done)
	if err != nil {
		log.Printf("prijem fajlova nije uspeo: %v", err)
	} else {
		log.Printf("primljeno fajlova: %d (%.1f MB)", d.Files, float64(d.got)/1e6)
	}
}

func (d *download) closeFile() {
	n := d.file.Name()
	d.file.Close()
	os.Chtimes(n, d.mod, d.mod)
	d.file = nil
}

// frame handles msgFetch, msgFile, msgData and msgEnd.
func (t *transfers) frame(f frame) {
	if len(f.body) < 4 {
		return
	}
	id, b := binary.BigEndian.Uint32(f.body), f.body[4:]
	if f.typ == msgFetch {
		go t.serve(id)
		return
	}
	t.mu.Lock()
	d := t.loads[id]
	t.mu.Unlock()
	if d == nil {
		return
	}
	select {
	case <-d.done:
		return
	default:
	}
	if f.typ == msgEnd {
		var err error
		if len(b) > 0 {
			err = errors.New(string(b))
		}
		t.finish(d, err)
		return
	}
	if err := d.accept(f.typ, b); err != nil {
		t.finish(d, err)
	}
}

func (d *download) accept(typ byte, b []byte) error {
	if typ == msgData {
		if d.file == nil {
			return errors.New("podaci bez fajla")
		}
		d.got += int64(len(b))
		_, err := d.file.Write(b)
		return err
	}
	if d.file != nil {
		d.closeFile()
	}
	var in fileInfo
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	rel := filepath.FromSlash(in.Path)
	if !filepath.IsLocal(rel) || strings.Contains(rel, ":") {
		return fmt.Errorf("neispravna putanja %q", in.Path)
	}
	p := filepath.Join(d.dir, rel)
	if in.Dir {
		return os.MkdirAll(p, 0o700)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	d.file, d.mod = f, time.Unix(0, in.Mod)
	if err != nil {
		d.file = nil
	}
	return err
}

// fail ends all unfinished downloads when the connection breaks.
func (t *transfers) fail() {
	t.mu.Lock()
	var open []*download
	for _, d := range t.loads {
		open = append(open, d)
	}
	t.loads, t.loadIDs = map[uint32]*download{}, nil
	t.mu.Unlock()
	for _, d := range open {
		select {
		case <-d.done:
		default:
			t.finish(d, errors.New("veza je prekinuta"))
		}
	}
}

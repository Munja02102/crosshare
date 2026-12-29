package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"crosshare/internal/win"
)

// Copied files are only announced to the other computer. Their contents travel
// when they are pasted, or right away if they are small.

type offer struct {
	ID    uint32
	Names []string // top-level names, in the order they were copied
	Files int
	Bytes int64

	// For files that are dragged over the edge rather than copied.
	Drag bool       `json:",omitempty"`
	Open bool       `json:",omitempty"` // to be opened there; an older program puts them on the clipboard
	Tree []treeItem `json:",omitempty"` // everything inside, unless there is too much
}

// treeItem is one file or folder of a drag.
type treeItem struct {
	Path string // relative, with forward slashes
	Dir  bool   `json:",omitempty"`
	Size int64  `json:",omitempty"`
	Mod  int64
}

const maxTree = 20_000

func windowsPath(p string) string { return filepath.FromSlash(p) }

func safePath(p string) bool { return filepath.IsLocal(p) && !strings.Contains(p, ":") }

// shared is what the other computer may ask for.
type shared struct {
	paths []string
	tree  []string // full paths of offer.Tree
}

// progress is one transfer, for the settings window.
type progress struct {
	Out   bool
	Name  string
	Files int
	Total int64
	done  atomic.Int64
	last  atomic.Int64 // when something moved, in Unix milliseconds
}

func (p *progress) add(n int) {
	p.done.Add(int64(n))
	p.last.Store(time.Now().UnixMilli())
}

func (o offer) progress(out bool) *progress {
	p := &progress{Out: out, Files: o.Files, Total: o.Bytes}
	if len(o.Names) > 0 {
		p.Name = o.Names[0]
	}
	return p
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
	moved *progress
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
	copied  uint32 // the latest offer made by copying
	shared  map[uint32]shared
	order   []uint32
	moving  map[[2]uint32]*progress // by direction and offer
	source  uint32                  // the offer that parts are being read from
	loads   map[uint32]*download
	loadIDs []uint32
}

func newTransfers(root string, send func(...frame) error) *transfers {
	return &transfers{send: send, root: root, shared: map[uint32]shared{}, moving: map[[2]uint32]*progress{}, loads: map[uint32]*download{}}
}

// announce offers local files to the other computer.
func (t *transfers) announce(paths []string) {
	id := t.newID()
	t.mu.Lock()
	t.copied = id
	t.mu.Unlock()
	t.offer(offer{ID: id}, paths)
}

// announceOpen offers files that the other computer should fetch and open.
func (t *transfers) announceOpen(paths []string) { t.offer(offer{ID: t.newID(), Open: true}, paths) }

// announceDrag offers files that are being dragged. An offer without names
// tells the other computer that nothing will come.
func (t *transfers) announceDrag(id uint32, paths []string) {
	t.offer(offer{ID: id, Drag: true}, paths)
}

func (t *transfers) newID() uint32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.nextID++
	return t.nextID
}

func (t *transfers) offer(o offer, paths []string) {
	var keep, tree []string
	whole := o.Drag
	used := map[string]bool{}
	for _, p := range paths {
		n := filepath.Base(p)
		if !safeName(n) || used[strings.ToLower(n)] {
			log.Printf("preskačem %s", p)
			continue
		}
		used[strings.ToLower(n)] = true
		keep, o.Names = append(keep, p), append(o.Names, n)
		filepath.WalkDir(p, func(at string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() && !d.Type().IsRegular() {
				return nil
			}
			i, err := d.Info()
			if err != nil {
				return nil
			}
			it := treeItem{Dir: d.IsDir(), Mod: i.ModTime().UnixNano()}
			if !it.Dir {
				it.Size = i.Size()
				o.Files, o.Bytes = o.Files+1, o.Bytes+i.Size()
			}
			if whole {
				rel, err := filepath.Rel(filepath.Dir(p), at)
				if whole = err == nil && len(tree) < maxTree && win.ValidDragPath(rel); whole {
					it.Path = filepath.ToSlash(rel)
					o.Tree, tree = append(o.Tree, it), append(tree, at)
				}
			}
			return nil
		})
	}
	if !whole {
		o.Tree, tree = nil, nil
	}
	t.mu.Lock()
	if !o.Drag && (len(keep) == 0 || !o.Open && o.ID != t.copied) { // something newer was copied meanwhile
		t.mu.Unlock()
		return
	}
	t.shared[o.ID] = shared{keep, tree}
	t.moving[[2]uint32{0, o.ID}] = o.progress(true)
	t.order = append(t.order, o.ID)
	if len(t.order) > 8 {
		delete(t.moving, [2]uint32{0, t.order[0]})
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
	s, ok := t.shared[id]
	p := t.moving[[2]uint32{0, id}]
	t.mu.Unlock()
	err := errors.New("fajlovi više nisu dostupni")
	if ok {
		err = nil
		p.done.Store(0)
		for _, top := range s.paths {
			if err = t.sendTree(id, top, p); err != nil {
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

// serveRead answers a request for one part of a file: offer, number of the
// request, file, place and length.
func (t *transfers) serveRead(b []byte) {
	if len(b) != 24 {
		return
	}
	id, file := binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[8:])
	at, n := int64(binary.BigEndian.Uint64(b[12:])), binary.BigEndian.Uint32(b[20:])
	out := append(append([]byte(nil), b[4:8]...), 0)
	t.mu.Lock()
	s, p := t.shared[id], t.moving[[2]uint32{0, id}]
	t.mu.Unlock()
	err := errors.New("fajlovi više nisu dostupni")
	if uint64(file) < uint64(len(s.tree)) && n <= partSize && at >= 0 {
		var f *os.File
		if f, err = os.Open(s.tree[file]); err == nil {
			out = append(out, make([]byte, n)...)
			var got int
			got, err = f.ReadAt(out[5:], at)
			f.Close()
			out = out[:5+got]
			if err == io.EOF {
				err = nil
			}
			p.add(got)
		}
	}
	if err != nil {
		log.Printf("slanje fajla nije uspelo: %v", err)
		out = append(append(out[:4], 1), err.Error()...)
	}
	t.send(frame{msgChunk, out})
}

// reading and received count what is read in parts, on the side that gets it.
func (t *transfers) reading(request []byte) {
	t.mu.Lock()
	t.source = binary.BigEndian.Uint32(request)
	t.mu.Unlock()
}

func (t *transfers) received(part []byte) {
	t.mu.Lock()
	p := t.moving[[2]uint32{1, t.source}]
	t.mu.Unlock()
	if p != nil && len(part) > 5 && part[4] == 0 {
		p.add(len(part) - 5)
	}
}

// active lists the transfers that are running, or have just finished.
func (t *transfers) active() (out []map[string]any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, p := range t.moving {
		if time.Now().UnixMilli()-p.last.Load() < 3000 {
			out = append(out, map[string]any{"id": k[0]<<31 | k[1], "out": p.Out, "name": p.Name, "files": p.Files, "total": p.Total, "done": min(p.done.Load(), p.Total)})
		}
	}
	slices.SortFunc(out, func(a, b map[string]any) int { return cmp.Compare(a["id"].(uint32), b["id"].(uint32)) })
	return out
}

func (t *transfers) sendTree(id uint32, top string, moved *progress) error {
	base := filepath.Dir(top)
	buf := append(tagged(id, nil), make([]byte, 256<<10)...) // the number of the offer goes before every part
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
			n, err := f.Read(buf[4:])
			if n > 0 {
				if err := t.send(frame{msgData, buf[:4+n]}); err != nil {
					return err
				}
				moved.add(n)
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
	for _, it := range d.Tree {
		if !safePath(windowsPath(it.Path)) || !win.ValidDragPath(windowsPath(it.Path)) || it.Size < 0 {
			return nil, fmt.Errorf("neispravna putanja %q", it.Path)
		}
	}
	dir, err := os.MkdirTemp(t.root, "")
	if err != nil {
		return nil, err
	}
	d.dir, d.moved = dir, d.offer.progress(false)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.moving[[2]uint32{1, d.ID}] = d.moved
	if d.ID > 8 {
		delete(t.moving, [2]uint32{1, d.ID - 8})
	}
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
		d.moved.add(len(b))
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
	if !safePath(rel) {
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

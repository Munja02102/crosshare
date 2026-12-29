package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"crosshare/internal/win"
)

// Dragging files over the edge.
//
// Windows does not let files be dragged from Explorer into a program that runs
// as administrator, which this one usually does. So the windows that take part
// in a drag belong to a helper: a second copy of the program with the rights of
// Explorer, which talks to the first one over two pipes.
//
// On the computer the files come from, the helper puts an almost invisible
// window under the cursor when somebody pushes the edge with the left button
// down. If files are being dragged, Windows tells that window about them; the
// button is then let go there, which ends the drag, and the person crosses.
//
// On the other computer the helper starts a new drag with the same files, with
// the button pressed on a window of its own. From there on it is an ordinary
// Windows drag, moved by the person's mouse.

// Messages between the two copies. The first group goes to the helper.
const (
	dragCatch  = 1 // look for files under this point
	dragTake   = 2 // the next drop is ours; answered with dragTaking
	dragHide   = 3 // stop looking
	dragGrab   = 4 // get ready to drag these files; answered with dragReady
	dragCancel = 5 // stop dragging; answered with dragStopped
	dragData   = 6 // part of a file that was asked for
	dragFail   = 7 // no more parts will come
	dragSettle = 8 // say dragWanted once the window under the cursor wants the files
	dragLook   = 9 // what is in this window? answered with dragSight; see send.go
	dragOpen   = 10

	dragFiles   = 20 // files were found
	dragTaking  = 21
	dragDropped = 22 // they were dropped on us
	dragReady   = 23
	dragMoving  = 24 // Windows is dragging the files
	dragStopped = 25
	dragDone    = 26 // the drag has ended
	dragRead    = 27 // part of a file is needed
	dragHello   = 28 // the helper works
	dragWanted  = 29
	dragSight   = 30
)

type grabOrder struct {
	X, Y  int32
	Offer uint32
	Files []string   `json:",omitempty"` // on this computer
	Items []treeItem `json:",omitempty"` // still on the other one
}

// ---- the program's side ----

type dragger struct {
	onFiles func(paths []string)
	onRead  func(request []byte)
	onDone  func()

	mu     sync.Mutex
	in     io.WriteCloser
	closed bool
	came   [32]chan struct{} // answers
	seen   chan sight
	looks  sync.Mutex // one look at a time
}

func startDragger(onFiles func([]string), onRead func([]byte), onDone func()) *dragger {
	d := &dragger{onFiles: onFiles, onRead: onRead, onDone: onDone, seen: make(chan sight, 1)}
	for i := range d.came {
		d.came[i] = make(chan struct{}, 1)
	}
	go func() {
		for wait := time.Second; ; wait = min(2*wait, time.Minute) {
			start := time.Now()
			err := d.run()
			d.mu.Lock()
			closed := d.closed
			d.mu.Unlock()
			if closed {
				return
			}
			d.onDone()
			log.Printf("pomoćnik za prevlačenje fajlova je stao (%v), pokrećem ga ponovo", err)
			if time.Since(start) > time.Minute {
				wait = time.Second
			}
			time.Sleep(wait)
		}
	}()
	return d
}

// run starts the helper and listens to it until it ends.
func (d *dragger) run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "-drag")
	cmd.Env = append(os.Environ(), "CROSSHARE_DRAG=1")                // the same for the tests' own program
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // no console
	if win.Elevated() {
		// When the program starts together with Windows, it may be ahead of Explorer.
		for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
			if shell, ok := win.ShellProcess(); ok {
				defer syscall.CloseHandle(shell)
				cmd.SysProcAttr.ParentProcess = shell
				break
			}
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = log.Writer()
	if err := cmd.Start(); err != nil {
		return err
	}
	d.mu.Lock()
	d.in = in
	if d.closed {
		in.Close()
	}
	d.mu.Unlock()
	for {
		f, err := readFrame(out)
		if err != nil {
			d.mu.Lock()
			d.in = nil
			d.mu.Unlock()
			in.Close()
			time.AfterFunc(time.Second, func() { cmd.Process.Kill() })
			if werr := cmd.Wait(); werr != nil {
				err = werr
			}
			return err
		}
		switch f.typ {
		case dragFiles:
			var paths []string
			if json.Unmarshal(f.body, &paths) == nil {
				go d.onFiles(paths)
			}
		case dragRead:
			d.onRead(f.body)
		case dragSight:
			var s sight
			json.Unmarshal(f.body, &s)
			select {
			case d.seen <- s:
			default:
			}
		default:
			if int(f.typ) < len(d.came) {
				select {
				case d.came[f.typ] <- struct{}{}:
				default:
				}
			}
			if f.typ == dragDone {
				d.onDone()
			}
		}
	}
}

func (d *dragger) send(typ byte, body []byte) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.in != nil && writeFrames(d.in, frame{typ, body}) == nil
}

// forget drops an answer left over from an earlier question.
func (d *dragger) forget(answer byte) {
	select {
	case <-d.came[answer]:
	default:
	}
}

func (d *dragger) wait(answer byte, limit time.Duration) bool {
	select {
	case <-d.came[answer]:
		return true
	case <-time.After(limit):
		return false
	}
}

func (d *dragger) ask(typ byte, body []byte, answer byte) bool {
	d.forget(answer)
	return d.send(typ, body) && d.wait(answer, 500*time.Millisecond)
}

func (d *dragger) catch(pt win.Point) {
	d.send(dragCatch, binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(pt.X)), uint32(pt.Y)))
}

// look asks what can be sent from a window. Browsers may take a moment.
func (d *dragger) look(h win.HWND) (s sight, ok bool) {
	d.looks.Lock()
	defer d.looks.Unlock()
	select {
	case <-d.seen: // too late for the one who asked
	default:
	}
	if !d.send(dragLook, binary.BigEndian.AppendUint64(nil, uint64(h))) {
		return s, false
	}
	select {
	case s = <-d.seen:
		return s, true
	case <-time.After(4 * time.Second):
		return s, false
	}
}

func (d *dragger) open(o openOrder) { b, _ := json.Marshal(o); d.send(dragOpen, b) }

// take makes the next drop on the helper's window count.
func (d *dragger) take() bool {
	d.forget(dragDropped)
	return d.ask(dragTake, nil, dragTaking)
}

// settle waits until the window under the cursor has said that it wants the
// files. Windows asks it only while the button is down, and Explorer needs a
// moment to answer, so letting go too quickly would lose the files.
func (d *dragger) settle() {
	d.forget(dragWanted)
	if d.send(dragSettle, nil) {
		d.wait(dragWanted, 700*time.Millisecond)
	}
}

func (d *dragger) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	if d.in != nil {
		d.in.Close() // the helper ends when nobody talks to it any more
	}
}

// ---- the helper's side ----

const catchSize = 90 // width of the window that looks for files

type dragHelper struct {
	hwnd  win.HWND
	outMu sync.Mutex
	out   io.Writer

	mu    sync.Mutex
	queue []frame

	taken, cancel atomic.Bool
	settle        atomic.Int32 // how often the window still has to say yes
	order         *grabOrder   // waiting for the button
	hideAt        time.Time
	over          bool // files are over the window now
	reads         partReader
	todo          chan frame // for errands
}

// errands looks into windows and opens things. Other programs may take long to
// answer, and the thread of the window must not wait for them.
func (h *dragHelper) errands() {
	runtime.LockOSThread()
	win.StartCOM()
	for f := range h.todo {
		if f.typ == dragOpen {
			var o openOrder
			if json.Unmarshal(f.body, &o) == nil {
				open(o)
			}
		} else if len(f.body) == 8 {
			b, _ := json.Marshal(lookAt(win.HWND(binary.BigEndian.Uint64(f.body))))
			h.say(dragSight, b)
		}
	}
}

func (h *dragHelper) say(typ byte, body []byte) {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	if writeFrames(h.out, frame{typ, body}) != nil {
		os.Exit(0)
	}
}

// runDragHelper is the helper's process.
func runDragHelper(in io.Reader, out io.Writer) {
	runtime.LockOSThread()
	win.DPIAware()
	if !win.OleInit() {
		log.Fatal("OLE nije dostupan")
	}
	h := &dragHelper{out: out, todo: make(chan frame, 16)}
	h.reads.ask = func(b []byte) { h.say(dragRead, b) }
	h.reads.next = rand.Uint32()
	proc := syscall.NewCallback(func(w, m, a, l uintptr) uintptr {
		switch m {
		case win.WM_APP:
			h.work()
			return 0
		case win.WM_LBUTTONDOWN:
			if o := h.order; o != nil {
				h.order = nil
				h.drag(o)
			}
			return 0
		case win.WM_TIMER:
			if !h.over && h.order == nil && time.Now().After(h.hideAt) {
				h.hide()
			}
			return 0
		}
		return win.DefProc(w, m, a, l)
	})
	win.Class("CrosShareDrag", proc)
	// layered, topmost, no taskbar button, never active
	h.hwnd = win.Create(0x80000|0x8|0x80|0x08000000, "CrosShareDrag", "", 0x80000000, 0, 0, catchSize, catchSize, 0)
	// One part in 255 cannot be seen, but the window still counts as being there.
	faint := make([]byte, catchSize*catchSize*4)
	for i := 3; i < len(faint); i += 4 {
		faint[i] = 1
	}
	win.SetLayered(h.hwnd, catchSize, catchSize, faint)
	target := &win.DropTarget{
		Enter: func(paths []string) bool {
			if h.order != nil {
				return false
			}
			h.over = true
			b, _ := json.Marshal(paths)
			h.say(dragFiles, b)
			return true
		},
		Leave: func() { h.over = false; h.hide() },
		Drop: func() bool {
			h.over = false
			h.hide()
			if !h.taken.Swap(false) {
				return false // the person let go at the edge without crossing
			}
			h.say(dragDropped, nil)
			return true
		},
	}
	if !target.Register(h.hwnd) {
		log.Fatal("Windows nije dozvolio prevlačenje")
	}
	win.Timer(h.hwnd, 100)
	go h.errands()
	go h.listen(in)
	h.say(dragHello, nil)
	win.Loop()
}

func (h *dragHelper) hide() { win.Show(h.hwnd, 0) }

func (h *dragHelper) showAt(x, y int32) {
	win.SetPos(h.hwnd, ^win.HWND(0), x-catchSize/2, y-catchSize/2, 0, 0, 0x1|0x10|0x40)
}

// listen answers at once what the window's thread may be too busy for, because
// it can be deep inside a drag or waiting for a part of a file.
func (h *dragHelper) listen(in io.Reader) {
	for {
		f, err := readFrame(in)
		if err != nil {
			os.Exit(0)
		}
		switch f.typ {
		case dragTake:
			h.taken.Store(true)
			h.say(dragTaking, nil)
		case dragCancel:
			h.cancel.Store(true)
			h.say(dragStopped, nil)
			h.post(f)
		case dragSettle:
			h.settle.Store(2) // the first answer may be about an older place
		case dragData:
			h.reads.arrived(f.body)
		case dragFail:
			h.reads.fail()
		case dragLook, dragOpen:
			select {
			case h.todo <- f:
			default:
			}
		default:
			h.post(f)
		}
	}
}

func (h *dragHelper) post(f frame) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.mu.Unlock()
	win.Post(h.hwnd, win.WM_APP, 0, 0)
}

func (h *dragHelper) work() {
	h.mu.Lock()
	q := h.queue
	h.queue = nil
	h.mu.Unlock()
	for _, f := range q {
		switch f.typ {
		case dragCatch:
			if len(f.body) == 8 && h.order == nil {
				h.taken.Store(false)
				h.hideAt = time.Now().Add(400 * time.Millisecond)
				h.showAt(int32(binary.BigEndian.Uint32(f.body)), int32(binary.BigEndian.Uint32(f.body[4:])))
			}
		case dragHide:
			h.over = false
			h.hide()
		case dragCancel:
			if h.order != nil { // the button never came
				h.order = nil
				h.hide()
				h.say(dragDone, nil)
			}
		case dragGrab:
			var o grabOrder
			if json.Unmarshal(f.body, &o) != nil {
				continue
			}
			h.cancel.Store(false)
			h.order = &o
			h.showAt(o.X, o.Y)
			h.say(dragReady, nil)
		}
	}
}

func (h *dragHelper) drag(o *grabOrder) {
	d := &win.DragData{Files: o.Files}
	for i, it := range o.Items {
		d.Items = append(d.Items, win.DragItem{Path: windowsPath(it.Path), Dir: it.Dir, Size: it.Size, Mod: time.Unix(0, it.Mod),
			Open: func() io.ReadSeeker { return h.reads.open(o.Offer, uint32(i), it.Size) }})
	}
	h.settle.Store(0)
	moving := false
	win.Drag(d, func() bool {
		if !moving {
			moving = true
			h.hide() // so that the window below gets the files
			h.say(dragMoving, nil)
		}
		return !h.cancel.Load()
	}, func(yes bool) {
		switch left := h.settle.Load(); {
		case left == 0:
		case !yes:
			h.settle.Store(2)
		case h.settle.Add(-1) == 0:
			h.say(dragWanted, nil)
		}
	})
	h.hide()
	h.say(dragDone, nil)
}

// ---- files read from the other computer ----

const (
	partSize  = 512 << 10
	partAhead = 8 // parts asked for before they are needed
	partLimit = 30 * time.Second
)

// partReader asks for parts of files and hands out the answers. Asking for a
// few parts in advance keeps the network busy, and never more than that means
// that a slow disk or a cancelled copy cannot fill up the memory.
type partReader struct {
	ask func(request []byte)

	mu      sync.Mutex
	next    uint32
	waiting map[uint32]*part
}

type part struct {
	done chan struct{}
	data []byte
	err  error
}

func (r *partReader) request(offer, file uint32, at int64, n int) *part {
	p := &part{done: make(chan struct{})}
	r.mu.Lock()
	r.next++
	id := r.next
	if r.waiting == nil {
		r.waiting = map[uint32]*part{}
	}
	r.waiting[id] = p
	r.mu.Unlock()
	b := binary.BigEndian.AppendUint32(nil, offer)
	b = binary.BigEndian.AppendUint32(b, id)
	b = binary.BigEndian.AppendUint32(b, file)
	b = binary.BigEndian.AppendUint64(b, uint64(at))
	r.ask(binary.BigEndian.AppendUint32(b, uint32(n)))
	return p
}

// arrived takes an answer: the number of the request, 0 if all is well, data.
func (r *partReader) arrived(b []byte) {
	if len(b) < 5 {
		return
	}
	id := binary.BigEndian.Uint32(b)
	r.mu.Lock()
	p := r.waiting[id]
	delete(r.waiting, id)
	r.mu.Unlock()
	if p == nil {
		return
	}
	p.data = b[5:]
	if b[4] != 0 {
		p.err = errors.New(string(b[5:]))
	}
	close(p.done)
}

func (r *partReader) fail() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, p := range r.waiting {
		p.err = errors.New("veza je prekinuta")
		close(p.done)
		delete(r.waiting, id)
	}
}

func (r *partReader) open(offer, file uint32, size int64) io.ReadSeeker {
	return &farFile{r: r, offer: offer, file: file, size: size, parts: map[int64]*part{}}
}

// farFile is one file on the other computer.
type farFile struct {
	r           *partReader
	offer, file uint32
	size, at    int64
	parts       map[int64]*part // by number
}

func (f *farFile) Seek(move int64, from int) (int64, error) {
	switch from {
	case io.SeekCurrent:
		move += f.at
	case io.SeekEnd:
		move += f.size
	}
	if move < 0 {
		return 0, errors.New("before the start")
	}
	f.at = move
	return move, nil
}

func (f *farFile) Read(b []byte) (int, error) {
	if f.at >= f.size {
		return 0, io.EOF
	}
	if len(b) == 0 {
		return 0, nil
	}
	n := f.at / partSize
	for i := range f.parts {
		if i < n || i >= n+partAhead {
			delete(f.parts, i)
		}
	}
	for i := n; i < n+partAhead && i*partSize < f.size; i++ {
		if f.parts[i] == nil {
			f.parts[i] = f.r.request(f.offer, f.file, i*partSize, int(min(partSize, f.size-i*partSize)))
		}
	}
	p := f.parts[n]
	select {
	case <-p.done:
	case <-time.After(partLimit):
		return 0, errors.New("drugi računar ne odgovara")
	}
	if p.err != nil {
		return 0, p.err
	}
	off := int(f.at - n*partSize)
	if off >= len(p.data) {
		return 0, errors.New("fajl je u međuvremenu skraćen")
	}
	c := copy(b, p.data[off:])
	f.at += int64(c)
	return c, nil
}

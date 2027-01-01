package win

import (
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Drag and drop between programs is COM. A COM object is a pointer to a struct
// whose first field points to a table of functions, so it can be made in Go:
// the table holds callbacks, and the struct is a Go struct that is kept alive
// here for as long as somebody holds a reference to it.
//
// Everything in this file must run on one thread that has called OleInit and
// keeps handling messages.

var (
	ole32 = syscall.NewLazyDLL("ole32.dll")

	pOleInitialize    = ole32.NewProc("OleInitialize")
	pOleUninitialize  = ole32.NewProc("OleUninitialize")
	pRevokeDragDrop   = ole32.NewProc("RevokeDragDrop")
	pRegisterDragDrop = ole32.NewProc("RegisterDragDrop")
	pDoDragDrop       = ole32.NewProc("DoDragDrop")
	pReleaseStgMedium = ole32.NewProc("ReleaseStgMedium")
	pCreateStdEnumFmt = shell32.NewProc("SHCreateStdEnumFmtEtc")
	pItemFromPath     = shell32.NewProc("SHCreateItemFromParsingName")
)

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	iidUnknown     = guid{0, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidStream      = guid{0x0C, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidSequential  = guid{0x0C733A30, 0x2A1C, 0x11CE, [8]byte{0xAD, 0xE5, 0, 0xAA, 0, 0x44, 0x77, 0x3D}}
	iidDataObject  = guid{0x10E, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidDropSource  = guid{0x121, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidDropTarget  = guid{0x122, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidAsync       = guid{0x3D8B0590, 0xF691, 0x11D2, [8]byte{0x8E, 0xA9, 0, 0x60, 0x97, 0xDF, 0x5B, 0xD4}}
	iidShellItem   = guid{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	bhidUIObject   = guid{0x3981E225, 0xF559, 0x11D3, [8]byte{0x8E, 0x3A, 0, 0xC0, 0x4F, 0x68, 0x37, 0xD5}}
	errNotImpl     = hr(0x80004001)
	errNoInterface = hr(0x80004002)
	errFormat      = hr(0x80040064)
	errRead        = hr(0x8003001E)
	errInvalid     = hr(0x80070057)
)

const (
	dropCopy    = 1
	doDrop      = 0x00040100
	doCancel    = 0x00040101
	useCursors  = 0x00040102
	tymedGlobal = 1
	tymedStream = 4
)

func hr(v uint32) uintptr { return uintptr(v) }

// OleInit prepares the calling thread, which must be locked.
func OleInit() bool {
	r, _, _ := pOleInitialize.Call(0)
	return int32(r) >= 0
}

// OleDone must run before a thread that has called OleInit ends, or Windows
// calls the objects made here when Go has already left the thread.
func OleDone() { pOleUninitialize.Call() }

// ---- objects ----

// object is the start of every COM object made here.
type object struct {
	table *uintptr
	refs  atomic.Int32
	ids   []guid
	other func(guid) uintptr // more interfaces, with a reference already added
	gone  func()
}

var alive sync.Map // *object → the struct around it, so that Go does not free it

func initObject(o *object, whole any, table []uintptr, ids ...guid) uintptr {
	o.table, o.ids = &table[0], append(ids, iidUnknown)
	o.refs.Store(1)
	alive.Store(o, whole)
	return uintptr(unsafe.Pointer(o))
}

func queryObject(this, id, out uintptr) uintptr {
	o, want, p := Ptr[object](this), *Ptr[guid](id), Ptr[uintptr](out)
	for _, g := range o.ids {
		if g == want {
			o.refs.Add(1)
			*p = this
			return 0
		}
	}
	if o.other != nil {
		if *p = o.other(want); *p != 0 {
			return 0
		}
	}
	*p = 0
	return errNoInterface
}

func holdObject(this uintptr) uintptr { return uintptr(Ptr[object](this).refs.Add(1)) }

func releaseObject(this uintptr) uintptr {
	o := Ptr[object](this)
	n := o.refs.Add(-1)
	if n == 0 {
		alive.Delete(o)
		if o.gone != nil {
			o.gone()
		}
	}
	return uintptr(n)
}

// table makes the list of functions of an interface. Every one starts with the
// same three.
func table(fs ...any) []uintptr {
	t := []uintptr{syscall.NewCallback(queryObject), syscall.NewCallback(holdObject), syscall.NewCallback(releaseObject)}
	for _, f := range fs {
		t = append(t, syscall.NewCallback(f))
	}
	return t
}

// call runs function n of an object that belongs to somebody else.
func call(obj uintptr, n int, args ...uintptr) uintptr {
	f := unsafe.Slice(*Ptr[*uintptr](obj), n+1)[n]
	r, _, _ := syscall.SyscallN(f, append([]uintptr{obj}, args...)...)
	return r
}

type formatEtc struct {
	format uint16
	device uintptr
	aspect uint32
	index  int32
	tymed  uint32
}

type medium struct {
	tymed  uint32
	handle uintptr
	owner  uintptr
}

// ---- receiving ----

// DropTarget is a window that files can be dragged over.
type DropTarget struct {
	object
	Enter func(paths []string) bool // files came over the window; false refuses them
	Leave func()
	Drop  func() bool // the files were let go here; false refuses them
	ok    bool
}

var dropTargetTable = sync.OnceValue(func() []uintptr {
	effect := func(p uintptr, ok bool) {
		if e := Ptr[uint32](p); ok && *e&dropCopy != 0 {
			*e = dropCopy // never "move", so the original stays where it is
		} else {
			*e = 0
		}
	}
	of := func(this uintptr) *DropTarget { return Ptr[DropTarget](this) }
	return table(
		func(this, data, keys, pt, eff uintptr) uintptr {
			t := of(this)
			paths := draggedFiles(data)
			t.ok = len(paths) > 0 && *Ptr[uint32](eff)&dropCopy != 0 && t.Enter(paths)
			effect(eff, t.ok)
			return 0
		},
		func(this, keys, pt, eff uintptr) uintptr { effect(eff, of(this).ok); return 0 },
		func(this uintptr) uintptr { of(this).ok = false; of(this).Leave(); return 0 },
		func(this, data, keys, pt, eff uintptr) uintptr {
			t := of(this)
			effect(eff, t.ok && t.Drop())
			t.ok = false
			return 0
		})
})

// Register connects the target to a window of this thread.
func (t *DropTarget) Register(h HWND) bool {
	p := initObject(&t.object, t, dropTargetTable(), iidDropTarget)
	r, _, _ := pRegisterDragDrop.Call(uintptr(h), p)
	return r == 0
}

// Revoke undoes Register.
func (t *DropTarget) Revoke(h HWND) {
	pRevokeDragDrop.Call(uintptr(h))
	releaseObject(uintptr(unsafe.Pointer(&t.object)))
}

func draggedFiles(data uintptr) []string {
	f := formatEtc{format: CF_HDROP, aspect: 1, index: -1, tymed: tymedGlobal}
	var m medium
	if call(data, 3, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&m))) != 0 {
		return nil
	}
	defer pReleaseStgMedium.Call(uintptr(unsafe.Pointer(&m)))
	return dropList(m.handle)
}

// ---- sending ----

// DragItem is one file or folder whose content does not have to be on this
// computer yet.
type DragItem struct {
	Path string // relative, with backslashes, at most 259 characters
	Dir  bool
	Size int64
	Mod  time.Time
	Open func() io.ReadSeeker
}

// DragData is what is being dragged: either Files, which are on this computer,
// or Items, which are read only when they are needed.
type DragData struct {
	object
	Files []string
	Items []DragItem

	async   asyncPart
	busy    atomic.Bool // the receiver is still copying in the background
	useSync atomic.Bool
}

// asyncPart is the second interface of the data. It lets Explorer copy on a
// thread of its own, with its progress window, after the drag has ended.
type asyncPart struct {
	table *uintptr
	data  *DragData
}

var (
	formatDescriptor = sync.OnceValue(func() uint16 { return uint16(ClipFormat("FileGroupDescriptorW")) })
	formatContents   = sync.OnceValue(func() uint16 { return uint16(ClipFormat("FileContents")) })

	dataTable = sync.OnceValue(func() []uintptr {
		no2 := func(this, a uintptr) uintptr { return errNotImpl }
		no3 := func(this, a, b uintptr) uintptr { return errNotImpl }
		no4 := func(this, a, b, c uintptr) uintptr { return errNotImpl }
		return table(
			func(this, f, m uintptr) uintptr { return Ptr[DragData](this).get(Ptr[formatEtc](f), Ptr[medium](m)) },
			no3, // GetDataHere
			func(this, f uintptr) uintptr {
				if !Ptr[DragData](this).has(Ptr[formatEtc](f)) {
					return errFormat
				}
				return 0
			},
			no3, // GetCanonicalFormatEtc
			no4, // SetData
			func(this, dir, out uintptr) uintptr {
				if dir != 1 {
					return errNotImpl
				}
				fs := Ptr[DragData](this).formats()
				r, _, _ := pCreateStdEnumFmt.Call(uintptr(len(fs)), uintptr(unsafe.Pointer(&fs[0])), out)
				return r
			},
			func(this, a, b, c, d uintptr) uintptr { return errNotImpl }, // DAdvise
			no2, no2)
	})

	asyncTable = sync.OnceValue(func() []uintptr {
		of := func(this uintptr) *DragData { return Ptr[asyncPart](this).data }
		whole := func(d *DragData) uintptr { return uintptr(unsafe.Pointer(&d.object)) }
		var t []uintptr
		for _, f := range []any{
			func(this, id, out uintptr) uintptr { return queryObject(whole(of(this)), id, out) },
			func(this uintptr) uintptr { return holdObject(whole(of(this))) },
			func(this uintptr) uintptr { return releaseObject(whole(of(this))) },
			func(this, on uintptr) uintptr { of(this).useSync.Store(on == 0); return 0 },
			func(this, out uintptr) uintptr {
				*Ptr[int32](out) = 1
				if of(this).useSync.Load() {
					*Ptr[int32](out) = 0
				}
				return 0
			},
			func(this, reserved uintptr) uintptr { of(this).busy.Store(true); return 0 },
			func(this, out uintptr) uintptr {
				*Ptr[int32](out) = 0
				if of(this).busy.Load() {
					*Ptr[int32](out) = 1
				}
				return 0
			},
			func(this, result, reserved, effects uintptr) uintptr { of(this).busy.Store(false); return 0 },
		} {
			t = append(t, syscall.NewCallback(f))
		}
		return t
	})
)

func (d *DragData) init() uintptr {
	d.async = asyncPart{&asyncTable()[0], d}
	d.other = func(id guid) uintptr {
		if id != iidAsync || len(d.Items) == 0 {
			return 0
		}
		d.refs.Add(1)
		return uintptr(unsafe.Pointer(&d.async))
	}
	return initObject(&d.object, d, dataTable(), iidDataObject)
}

func (d *DragData) formats() []formatEtc {
	if len(d.Items) == 0 {
		return []formatEtc{{format: CF_HDROP, aspect: 1, index: -1, tymed: tymedGlobal}}
	}
	return []formatEtc{{format: formatDescriptor(), aspect: 1, index: -1, tymed: tymedGlobal}, {format: formatContents(), aspect: 1, index: -1, tymed: tymedStream}}
}

func (d *DragData) has(f *formatEtc) bool {
	for _, g := range d.formats() {
		if f.format == g.format && f.aspect == g.aspect && f.tymed&g.tymed != 0 {
			return true
		}
	}
	return false
}

func (d *DragData) get(f *formatEtc, m *medium) uintptr {
	if !d.has(f) {
		return errFormat
	}
	*m = medium{}
	switch f.format {
	case CF_HDROP:
		m.tymed, m.handle = tymedGlobal, globalCopy(DropFiles(d.Files))
	case formatDescriptor():
		m.tymed, m.handle = tymedGlobal, globalCopy(describe(d.Items))
	default:
		if f.index < 0 || int(f.index) >= len(d.Items) || d.Items[f.index].Dir {
			return errInvalid
		}
		m.tymed, m.handle = tymedStream, newStream(d.Items[f.index])
	}
	if m.handle == 0 {
		return hr(0x8007000E) // out of memory
	}
	return 0
}

// describe builds a FILEGROUPDESCRIPTORW.
func describe(items []DragItem) []byte {
	type descriptor struct {
		flags                    uint32
		_                        [32]byte
		attributes               uint32
		created, accessed, wrote syscall.Filetime
		sizeHigh, sizeLow        uint32
		name                     [260]uint16
	}
	const size = int(unsafe.Sizeof(descriptor{}))
	b := make([]byte, 4+size*len(items))
	*(*uint32)(unsafe.Pointer(&b[0])) = uint32(len(items))
	for i, it := range items {
		// attributes, time written, progress window, wide characters
		x := descriptor{flags: 0x4 | 0x20 | 0x4000 | 0x80000000, attributes: 0x80, wrote: syscall.NsecToFiletime(it.Mod.UnixNano())}
		if it.Dir {
			x.attributes = 0x10
		} else {
			x.flags |= 0x40 // size
			x.sizeHigh, x.sizeLow = uint32(it.Size>>32), uint32(it.Size)
		}
		u, _ := syscall.UTF16FromString(it.Path)
		copy(x.name[:259], u)
		copy(b[4+i*size:], unsafe.Slice((*byte)(unsafe.Pointer(&x)), size))
	}
	return b
}

// ValidDragPath reports whether a relative path fits in a drag.
func ValidDragPath(p string) bool {
	u, err := syscall.UTF16FromString(p)
	return err == nil && len(u) <= 260 && !strings.Contains(p, "/")
}

func globalCopy(data []byte) uintptr {
	h, _, _ := pGlobalAlloc.Call(2, uintptr(max(len(data), 1)))
	if h == 0 {
		return 0
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return 0
	}
	copy(unsafe.Slice(Ptr[byte](p), len(data)), data)
	pGlobalUnlock.Call(h)
	return h
}

// stream is one file being read by the program that received it.
type stream struct {
	object
	item DragItem
	r    io.ReadSeeker
}

var streamTable = sync.OnceValue(func() []uintptr {
	of := func(this uintptr) *stream { return Ptr[stream](this) }
	return table(
		func(this, buf, n, done uintptr) uintptr {
			got, err := io.ReadFull(of(this).r, unsafe.Slice(Ptr[byte](buf), uint32(n)))
			if done != 0 {
				*Ptr[uint32](done) = uint32(got)
			}
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return errRead
			}
			if got < int(uint32(n)) {
				return 1 // the end
			}
			return 0
		},
		func(this, a, b, c uintptr) uintptr { return errNotImpl }, // Write
		func(this, move, origin, out uintptr) uintptr {
			at, err := of(this).r.Seek(int64(move), int(uint32(origin)))
			if err != nil {
				return errInvalid
			}
			if out != 0 {
				*Ptr[int64](out) = at
			}
			return 0
		},
		func(this, a uintptr) uintptr { return errNotImpl },          // SetSize
		func(this, a, b, c, d uintptr) uintptr { return errNotImpl }, // CopyTo
		func(this, a uintptr) uintptr { return errNotImpl },          // Commit
		func(this uintptr) uintptr { return errNotImpl },             // Revert
		func(this, a, b, c uintptr) uintptr { return errNotImpl },    // LockRegion
		func(this, a, b, c uintptr) uintptr { return errNotImpl },    // UnlockRegion
		func(this, out, flag uintptr) uintptr {
			*Ptr[statStg](out) = statStg{kind: 2, size: of(this).item.Size, wrote: syscall.NsecToFiletime(of(this).item.Mod.UnixNano())}
			return 0
		},
		func(this, a uintptr) uintptr { return errNotImpl }) // Clone
})

type statStg struct {
	name                     uintptr
	kind                     uint32
	size                     int64
	wrote, created, accessed syscall.Filetime
	mode, locks              uint32
	class                    guid
	state, reserved          uint32
}

func newStream(it DragItem) uintptr {
	s := &stream{item: it, r: it.Open()}
	s.gone = func() {
		if c, ok := s.r.(io.Closer); ok {
			c.Close()
		}
	}
	return initObject(&s.object, s, streamTable(), iidStream, iidSequential)
}

type dropSource struct {
	object
	next   func() bool
	wanted func(bool)
}

var dropSourceTable = sync.OnceValue(func() []uintptr {
	return table(
		func(this, escape, keys uintptr) uintptr {
			s := Ptr[dropSource](this)
			switch {
			case !s.next() || uint32(escape) != 0:
				return doCancel
			case keys&1 == 0: // the left button is up
				return doDrop
			}
			return 0
		},
		func(this, effect uintptr) uintptr {
			Ptr[dropSource](this).wanted(uint32(effect)&^0x80000000 != 0) // that bit is for scrolling
			return useCursors
		})
})

// Drag carries the data under the cursor until the left button is let go. The
// button must be down, pressed on a window of this thread. next runs all the
// time and stops the drag by returning false. wanted hears whether the window
// under the cursor would take the data. Drag reports whether some program took
// it; that program may still be copying then.
func Drag(d *DragData, next func() bool, wanted func(bool)) bool {
	data := d.init()
	defer releaseObject(data)
	src := &dropSource{next: next, wanted: wanted}
	source := initObject(&src.object, src, dropSourceTable(), iidDropSource)
	defer releaseObject(source)
	var effect uint32
	r, _, _ := pDoDragDrop.Call(data, source, dropCopy, uintptr(unsafe.Pointer(&effect)))
	return r == doDrop && effect != 0
}

// Copying reports whether the receiver is still copying in the background.
func (d *DragData) Copying() bool { return d.busy.Load() }

// DropInto gives the data to a folder just as if it were dropped there, but
// without the mouse. The tests use it to try the data on the real Explorer code.
func DropInto(d *DragData, folder string) bool {
	data := d.init()
	defer releaseObject(data)
	var item, target uintptr
	if r, _, _ := pItemFromPath.Call(uintptr(unsafe.Pointer(utf16(folder))), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); r != 0 {
		return false
	}
	defer call(item, 2)
	if call(item, 3, 0, uintptr(unsafe.Pointer(&bhidUIObject)), uintptr(unsafe.Pointer(&iidDropTarget)), uintptr(unsafe.Pointer(&target))) != 0 {
		return false
	}
	defer call(target, 2)
	return feed(data, target)
}

// Offer lets the data pass over a target of this process and drops it there.
func (t *DropTarget) Offer(d *DragData) bool {
	data := d.init()
	defer releaseObject(data)
	return feed(data, uintptr(unsafe.Pointer(&t.object)))
}

func feed(data, target uintptr) bool {
	effect := new(uint32)
	defer runtime.KeepAlive(effect)
	at := uintptr(unsafe.Pointer(effect))
	*effect = dropCopy
	if call(target, 3, data, 1, 0, at) != 0 || *effect == 0 {
		call(target, 5)
		return false
	}
	*effect = dropCopy
	if call(target, 4, 1, 0, at) != 0 || *effect == 0 {
		call(target, 5)
		return false
	}
	*effect = dropCopy
	return call(target, 6, data, 0, 0, at) == 0 && *effect != 0
}

// Pump handles the messages that are waiting, without waiting for more.
func Pump() {
	var m Msg
	for {
		r, _, _ := pPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
		if r == 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

var pPeekMessage = user32.NewProc("PeekMessageW")

// ---- the rights of an ordinary program ----

var (
	pGetShellWindow = user32.NewProc("GetShellWindow")
	pOpenProcess    = kernel32.NewProc("OpenProcess")
)

// ShellProcess opens Explorer, so that a program can be started as its child
// and get its rights: Windows does not let files be dragged from ordinary
// programs into one that runs as administrator. The caller closes the handle.
func ShellProcess() (syscall.Handle, bool) {
	h, _, _ := pGetShellWindow.Call()
	if h == 0 {
		return 0, false
	}
	_, pid := WindowThread(HWND(h))
	p, _, _ := pOpenProcess.Call(0x0080|0x0040, 0, uintptr(pid)) // make a child, copy handles
	return syscall.Handle(p), p != 0
}

// Crashes waits until a process ends, but not longer than limit, and reports
// whether it ended with an error.
func Crashes(pid int, limit time.Duration) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE|0x1000, false, uint32(pid)) // wait for it, ask how it ended
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	if e, err := syscall.WaitForSingleObject(h, uint32(limit.Milliseconds())); err != nil || e != syscall.WAIT_OBJECT_0 {
		return false
	}
	var code uint32
	return syscall.GetExitCodeProcess(h, &code) == nil && code != 0
}

// Stronger reports whether a window belongs to a program with more rights than
// this one. Windows then hides its input from us and does not let us click or
// type in it.
func Stronger(h HWND) bool {
	_, pid := WindowThread(h)
	return pid != 0 && !Elevated() && strongerProcess(pid)
}

func strongerProcess(pid uint32) bool {
	p, err := syscall.OpenProcess(0x1000, false, pid) // ask about it
	if err != nil {
		return err == syscall.ERROR_ACCESS_DENIED
	}
	defer syscall.CloseHandle(p)
	var t syscall.Token
	if err := syscall.OpenProcessToken(p, syscall.TOKEN_QUERY, &t); err != nil {
		return err == syscall.ERROR_ACCESS_DENIED
	}
	defer t.Close()
	return elevated(t)
}

// Elevated reports whether this process runs as administrator.
func Elevated() bool {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer t.Close()
	return elevated(t)
}

func elevated(t syscall.Token) bool {
	var on, n uint32
	err := syscall.GetTokenInformation(t, 20, (*byte)(unsafe.Pointer(&on)), 4, &n)
	return err == nil && on != 0
}

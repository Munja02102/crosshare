package win

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Pictures travel as H.264, made and read by the graphics card through Media
// Foundation. Only the compressed frames ever reach the processor.

var (
	mfplat = syscall.NewLazyDLL("mfplat.dll")

	pMFStartup             = mfplat.NewProc("MFStartup")
	pMFTEnumEx             = mfplat.NewProc("MFTEnumEx")
	pMFCreateMediaType     = mfplat.NewProc("MFCreateMediaType")
	pMFCreateDeviceManager = mfplat.NewProc("MFCreateDXGIDeviceManager")
	pMFCreateSurfaceBuffer = mfplat.NewProc("MFCreateDXGISurfaceBuffer")
	pMFCreateMemoryBuffer  = mfplat.NewProc("MFCreateMemoryBuffer")
	pMFCreateSample        = mfplat.NewProc("MFCreateSample")
	pCoTaskMemFree         = ole32.NewProc("CoTaskMemFree")
	pCoCreateInstance      = ole32.NewProc("CoCreateInstance")
)

func mediaGUID(a uint32) guid {
	return guid{a, 0, 0x10, [8]byte{0x80, 0, 0, 0xAA, 0, 0x38, 0x9B, 0x71}}
}

var (
	typeVideo = mediaGUID(0x73646976)
	typeNV12  = mediaGUID(0x3231564E)
	typeH264  = mediaGUID(0x34363248)

	mtMajor     = guid{0x48EBA18E, 0xF8C9, 0x4687, [8]byte{0xBF, 0x11, 0x0A, 0x74, 0xC9, 0xF9, 0x6A, 0x8F}}
	mtSub       = guid{0xF7E34C9A, 0x42E8, 0x4714, [8]byte{0xB7, 0x4B, 0xCB, 0x29, 0xD7, 0x2C, 0x35, 0xE5}}
	mtSize      = guid{0x1652C33D, 0xD6B2, 0x4012, [8]byte{0xB8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xA3, 0x7D}}
	mtRate      = guid{0xC459A2E8, 0x3D2C, 0x4E44, [8]byte{0xB1, 0x32, 0xFE, 0xE5, 0x15, 0x6C, 0x7B, 0xB0}}
	mtInterlace = guid{0xE2724BB8, 0xE676, 0x4806, [8]byte{0xB4, 0xB2, 0xA8, 0xD6, 0xEF, 0xB4, 0x4C, 0xCD}}
	mtBitrate   = guid{0x20332624, 0xFB0D, 0x4D9E, [8]byte{0xBD, 0x0D, 0xCB, 0xF6, 0x78, 0x6C, 0x10, 0x2E}}
	mtProfile   = guid{0xAD76A80B, 0x2D5C, 0x4E0B, [8]byte{0xB3, 0x75, 0x64, 0xE5, 0x20, 0x13, 0x70, 0x36}}

	attrUnlock     = guid{0xE5666D6B, 0x3422, 0x4EB6, [8]byte{0xA4, 0x21, 0xDA, 0x7D, 0xB1, 0xF8, 0xE2, 0x07}}
	attrLowLatency = guid{0x9C27891A, 0xED7A, 0x40E1, [8]byte{0x88, 0xE8, 0xB2, 0x27, 0x27, 0xA0, 0x24, 0xEE}}

	codecRateMode = guid{0x1C0608E9, 0x370C, 0x4710, [8]byte{0x8A, 0x58, 0xCB, 0x61, 0x81, 0xC4, 0x24, 0x23}}
	codecQuality  = guid{0xFCBF57A3, 0x7EA5, 0x4B0C, [8]byte{0x96, 0x44, 0x69, 0xB4, 0x0C, 0x39, 0xC3, 0x91}}
	codecSpeed    = guid{0x98332DF8, 0x03CD, 0x476B, [8]byte{0x89, 0xFA, 0x3F, 0x9E, 0x44, 0x2D, 0xEC, 0x9F}}
	codecGOP      = guid{0x95F31B26, 0x95A4, 0x41AA, [8]byte{0x93, 0x03, 0x24, 0x6A, 0x7F, 0xC6, 0xEE, 0xF1}}
	codecBFrames  = guid{0x8D390AAC, 0xDC5C, 0x4200, [8]byte{0xB5, 0x7F, 0x81, 0x4D, 0x04, 0xBA, 0xBA, 0xB2}}

	iidTransform   = guid{0xBF94C121, 0x5B05, 0x4E6F, [8]byte{0x80, 0x00, 0xBA, 0x59, 0x89, 0x61, 0x41, 0x4D}}
	iidEvents      = guid{0x2CD0BD52, 0xBCD5, 0x4B89, [8]byte{0xB6, 0x2C, 0xEA, 0xDC, 0x0C, 0x03, 0x1E, 0x7D}}
	iidCodec       = guid{0x901DB4C7, 0x31CE, 0x41A2, [8]byte{0x85, 0xDC, 0x8F, 0xA0, 0xBF, 0x41, 0xB8, 0xDA}}
	iidDXGIBuffer  = guid{0xE7174CFA, 0x1C9E, 0x48B1, [8]byte{0x88, 0x66, 0x62, 0x62, 0x26, 0xBF, 0xC2, 0x58}}
	iidDXGIFactory = guid{0x50C83A1C, 0xE072, 0x4C48, [8]byte{0x87, 0xB0, 0x36, 0x30, 0xFA, 0x36, 0xA6, 0xD0}}
	catEncoder     = guid{0xF79EAC7D, 0xE545, 0x4387, [8]byte{0xBD, 0xEE, 0xD6, 0x47, 0xD7, 0xBD, 0xE4, 0x2A}}
	clsDecoder     = guid{0x62CE7E72, 0x4C71, 0x4D20, [8]byte{0xB1, 0x5D, 0x45, 0x28, 0x31, 0xA8, 0x7D, 0x9D}}
)

const (
	streamChange = 0xC00D6D61
	needMore     = 0xC00D6D72
	newLength    = 0xC00D36B4 // the type is not accepted
)

var startMedia = sync.OnceValue(func() error {
	return attempt(func() {
		if pMFStartup.Find() != nil {
			panic(comError{"Windows nema Media Foundation", 0x80004005})
		}
		r, _, _ := pMFStartup.Call(0x20070, 0)
		must("Media Foundation", r)
	})
})

// WarmUp loads the parts of Windows that encode and decode.
func WarmUp() { startMedia() }

func mediaType(sub guid, w, h int32) (t uintptr) {
	r, _, _ := pMFCreateMediaType.Call(ptr(&t))
	must("vrsta slike", r)
	set := func(k, v guid) { call(t, 24, ptr(&k), ptr(&v)) }
	set(mtMajor, typeVideo)
	set(mtSub, sub)
	k := mtSize
	call(t, 22, ptr(&k), uintptr(uint64(w)<<32|uint64(h)))
	k2 := mtRate
	call(t, 22, ptr(&k2), uintptr(uint64(60)<<32|1))
	setNumber(t, mtInterlace, 2) // progressive
	return t
}

func setNumber(attrs uintptr, k guid, v uint32) uintptr { return call(attrs, 21, ptr(&k), uintptr(v)) }

func (g *GPU) manager() (m uintptr) {
	var token uint32
	r, _, _ := pMFCreateDeviceManager.Call(ptr(&token), ptr(&m))
	must("grafička karta", r)
	must("grafička karta", call(m, 7, g.dev, uintptr(token)))
	return m
}

func (g *GPU) texture(w, h int32, format, bind uint32) (t uintptr) {
	d := [11]uint32{uint32(w), uint32(h), 1, 1, format, 1, 0, 0, bind, 0, 0}
	must("slika na grafičkoj karti", call(g.dev, 5, ptr(&d), 0, ptr(&t)))
	return t
}

// ---- converting ----

// How the colours of a picture are written down.
const (
	colorRGB = 0
	colorYUV = 1<<2 | 1<<4 // BT.709, 16 to 235
)

// converter changes the format and the size of pictures on the graphics card.
type converter struct {
	g          *GPU
	enum, proc uintptr
}

func (g *GPU) converter(inW, inH, outW, outH int32, in, out uint32) *converter {
	c := &converter{g: g}
	d := [10]uint32{0, 60, 1, uint32(inW), uint32(inH), 60, 1, uint32(outW), uint32(outH), 1} // for speed
	must("pretvaranje slike", call(g.vdev, 10, ptr(&d), ptr(&c.enum)))
	must("pretvaranje slike", call(g.vdev, 4, c.enum, 0, ptr(&c.proc)))
	call(g.vctx, 27, c.proc, 0, 0)
	call(g.vctx, 37, c.proc, 0, 0) // no improvements of the picture
	call(g.vctx, 28, c.proc, 0, ptr(&in))
	call(g.vctx, 15, c.proc, ptr(&out))
	return c
}

func (c *converter) target(tex uintptr) (view uintptr) {
	d := [4]uint32{1, 0, 0, 0}
	must("pretvaranje slike", call(c.g.vdev, 9, tex, c.enum, ptr(&d), ptr(&view)))
	return view
}

func (c *converter) convert(tex uintptr, slice uint32, from Rect, view uintptr, to Rect) {
	d := [5]uint32{0, 1, 0, slice, 0}
	var in uintptr
	must("pretvaranje slike", call(c.g.vdev, 8, tex, c.enum, ptr(&d), ptr(&in)))
	defer release(in)
	call(c.g.vctx, 30, c.proc, 0, 1, ptr(&from))
	call(c.g.vctx, 31, c.proc, 0, 1, ptr(&to))
	call(c.g.vctx, 13, c.proc, 1, ptr(&to))
	s := struct {
		enable, outIndex, inIndex, past, future uint32
		surfaces                                [6]uintptr
	}{enable: 1}
	s.surfaces[1] = in
	must("pretvaranje slike", call(c.g.vctx, 53, c.proc, view, 0, 1, ptr(&s)))
}

func (c *converter) close() {
	if c != nil {
		release(c.proc, c.enum)
	}
}

// ---- encoding ----

// Encoder turns pictures into H.264. A picture may be given whenever Ready has
// something; what comes out is handed over in the same order, on another thread.
type Encoder struct {
	Ready chan struct{}

	g           *GPU
	w, h        int32
	out         func([]byte)
	conv        *converter
	nv12, view  [4]uintptr
	turn        int
	n           int64
	activate, t uintptr
	events      uintptr
	soft        bool // the processor does it
	staging     uintptr
	closed      atomic.Bool
	done        chan struct{}
}

// NewEncoder prepares an encoder for pictures of one size. quality goes from 1
// to 100.
func (g *GPU) NewEncoder(w, h int32, quality uint32, out func([]byte)) (*Encoder, error) {
	if err := startMedia(); err != nil {
		return nil, err
	}
	hard := uint32(0x4 | 0x40)
	if os.Getenv("CROSSHARE_SOFT_VIDEO") != "" { // for tests
		hard = 0
	}
	if hard != 0 {
		if e, err := g.newEncoder(w, h, quality, out, hard); err == nil {
			return e, nil
		}
	}
	return g.newEncoder(w, h, quality, out, 0x1|0x40)
}

func (g *GPU) newEncoder(w, h int32, quality uint32, out func([]byte), flags uint32) (*Encoder, error) {
	w, h = max(w&^1, 2), max(h&^1, 2)
	e := &Encoder{Ready: make(chan struct{}, 16), g: g, w: w, h: h, out: out, soft: flags&1 != 0, done: make(chan struct{})}
	err := attempt(func() {
		e.conv = g.converter(w, h, w, h, colorRGB, colorYUV)
		for i := range e.nv12 {
			e.nv12[i] = g.texture(w, h, 103, 0x20)
			e.view[i] = e.conv.target(e.nv12[i])
		}
		var list uintptr
		var n uint32
		cat, info := catEncoder, [2]guid{typeVideo, typeH264}
		r, _, _ := pMFTEnumEx.Call(ptr(&cat), uintptr(flags), 0, ptr(&info), ptr(&list), ptr(&n))
		must("koder", r)
		if n == 0 {
			panic(comError{errNoVideo.Error(), 0x80004005})
		}
		all := unsafe.Slice(Ptr[uintptr](list), n)
		e.activate = all[0]
		release(all[1:]...)
		pCoTaskMemFree.Call(list)
		id := iidTransform
		must("koder", call(e.activate, 33, ptr(&id), ptr(&e.t)))
		if !e.soft {
			var a uintptr
			must("koder", call(e.t, 8, ptr(&a)))
			setNumber(a, attrUnlock, 1)
			setNumber(a, attrLowLatency, 1)
			release(a)
			m := g.manager()
			r := call(e.t, 23, 2, m)
			release(m)
			must("koder", r)
		}
		e.tune(quality)
		o := mediaType(typeH264, w, h)
		defer release(o)
		setNumber(o, mtBitrate, 20_000_000)
		setNumber(o, mtProfile, 77)
		must("koder ne prima ovu veličinu", call(e.t, 16, 0, o, 0))
		in := mediaType(typeNV12, w, h)
		defer release(in)
		must("koder ne prima ovu veličinu", call(e.t, 15, 0, in, 0))
		if !e.soft {
			e.events = query(e.t, iidEvents)
		}
		call(e.t, 23, 0x10000000, 0)
		must("koder", call(e.t, 23, 0x10000003, 0))
	})
	if err != nil {
		close(e.done)
		e.Close()
		return nil, err
	}
	if e.soft {
		close(e.done)
		e.Ready <- struct{}{}
	} else {
		go e.listen()
	}
	return e, nil
}

// tune asks for even quality, no waiting for later pictures, and speed. An
// encoder may not know some of these.
func (e *Encoder) tune(quality uint32) {
	var api uintptr
	id := iidCodec
	if int32(call(e.t, 0, ptr(&id), ptr(&api))) < 0 {
		return
	}
	defer release(api)
	set := func(k guid, kind, v uint64) {
		x := [3]uint64{kind, v, 0}
		call(api, 9, ptr(&k), ptr(&x))
	}
	const number, boolean = 19, 11
	set(attrLowLatency, boolean, 0xFFFF)
	set(codecRateMode, number, 3)
	set(codecQuality, number, uint64(quality))
	set(codecBFrames, number, 0)
	set(codecGOP, number, 100_000) // nothing gets lost on the way, so one whole picture is enough
	set(codecSpeed, number, 20)    // half the traffic of 0, and hardly slower
}

// Encode takes a picture. The caller has received from Ready.
func (e *Encoder) Encode(p *Picture) error {
	return attempt(func() {
		e.turn = (e.turn + 1) % len(e.nv12)
		all := Rect{0, 0, e.w, e.h}
		e.conv.convert(p.tex, 0, all, e.view[e.turn], all)
		var buf uintptr
		if e.soft {
			buf = e.download(e.nv12[e.turn])
		} else {
			id := iidTexture
			r, _, _ := pMFCreateSurfaceBuffer.Call(ptr(&id), e.nv12[e.turn], 0, 0, ptr(&buf))
			must("koder", r)
			var n uint32
			call(buf, 7, ptr(&n))
			call(buf, 6, uintptr(n))
		}
		s := sampleOf(buf, e.n)
		e.n++
		r := call(e.t, 24, 0, s, 0)
		release(s)
		must("koder", r)
		if e.soft {
			for e.take() {
			}
			e.Ready <- struct{}{}
		}
	})
}

// sampleOf wraps a buffer, which now belongs to the sample.
func sampleOf(buf uintptr, n int64) (s uintptr) {
	r, _, _ := pMFCreateSample.Call(ptr(&s))
	must("slika", r)
	call(s, 42, buf)
	call(s, 36, uintptr(n*166667))
	call(s, 38, 166667)
	release(buf)
	return s
}

// download copies a picture to the processor's memory.
func (e *Encoder) download(tex uintptr) (buf uintptr) {
	g := e.g
	if e.staging == 0 {
		d := [11]uint32{uint32(e.w), uint32(e.h), 1, 1, 103, 1, 0, 3, 0, 0x20000, 0}
		must("kopija slike", call(g.dev, 5, ptr(&d), 0, ptr(&e.staging)))
	}
	call(g.ctx, 47, e.staging, tex)
	n := uintptr(e.w) * uintptr(e.h) * 3 / 2
	r, _, _ := pMFCreateMemoryBuffer.Call(n, ptr(&buf))
	must("kopija slike", r)
	var to uintptr
	must("kopija slike", call(buf, 3, ptr(&to), 0, 0))
	var m mapped
	must("kopija slike", call(g.ctx, 14, e.staging, 0, 1, 0, ptr(&m)))
	for y := range uintptr(e.h) * 3 / 2 {
		copy(unsafe.Slice(Ptr[byte](to+y*uintptr(e.w)), e.w), unsafe.Slice(Ptr[byte](m.data+y*uintptr(m.row)), e.w))
	}
	call(g.ctx, 15, e.staging, 0)
	call(buf, 4)
	call(buf, 6, n)
	return buf
}

// listen waits for the encoder's messages, so nothing has to be asked in turns.
func (e *Encoder) listen() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(e.done)
	PrioritizeThread(PriorityHigh)
	for {
		var ev uintptr
		if int32(call(e.events, 3, 0, ptr(&ev))) < 0 {
			return
		}
		var kind uint32
		call(ev, 33, ptr(&kind))
		release(ev)
		switch kind {
		case 601: // wants a picture
			select {
			case e.Ready <- struct{}{}:
			default:
			}
		case 602: // has one
			e.take()
		}
	}
}

// outputBuffer is MFT_OUTPUT_DATA_BUFFER.
type outputBuffer struct {
	id     uint32
	sample uintptr
	status uint32
	events uintptr
}

func (e *Encoder) take() bool {
	var o outputBuffer
	if e.soft {
		var buf uintptr
		pMFCreateMemoryBuffer.Call(uintptr(e.w)*uintptr(e.h)*2+1<<16, ptr(&buf))
		pMFCreateSample.Call(ptr(&o.sample))
		call(o.sample, 42, buf)
		release(buf)
	}
	var status uint32
	r := uint32(call(e.t, 25, 0, 1, ptr(&o), ptr(&status)))
	defer func() { release(o.sample, o.events) }()
	if r == streamChange {
		var t uintptr
		if int32(call(e.t, 14, 0, 0, ptr(&t))) >= 0 {
			call(e.t, 16, 0, t, 0)
			release(t)
		}
		return true
	}
	if int32(r) < 0 || o.sample == 0 {
		return false
	}
	var buf, data uintptr
	var n uint32
	if int32(call(o.sample, 41, ptr(&buf))) < 0 {
		return false
	}
	defer release(buf)
	if int32(call(buf, 3, ptr(&data), 0, ptr(&n))) < 0 {
		return false
	}
	b := append([]byte(nil), unsafe.Slice(Ptr[byte](data), n)...)
	call(buf, 4)
	if !e.closed.Load() {
		e.out(b)
	}
	return true
}

func (e *Encoder) Close() {
	if e.closed.Swap(true) {
		return
	}
	if e.activate != 0 {
		call(e.activate, 34) // also ends listen
	}
	<-e.done
	release(e.events, e.t, e.activate, e.staging)
	for i := range e.nv12 {
		release(e.view[i], e.nv12[i])
	}
	e.conv.close()
}

// ---- decoding and showing ----

// Screen shows H.264 in a window. All of it must be used from one thread.
type Screen struct {
	g              *GPU
	hwnd           HWND
	chain, back    uintptr
	view           uintptr
	winW, winH     int32
	picW, picH     int32
	conv           *converter
	convAt         [2]size
	texSize        size
	t              uintptr
	n              int64
	last           uintptr // the decoded picture, to draw it again in another size
	lastTex        uintptr
	lastSlice      uint32
	Frames, Hidden int
}

func (g *GPU) NewScreen(h HWND, w, hh int32) (*Screen, error) {
	if err := startMedia(); err != nil {
		return nil, err
	}
	s := &Screen{g: g, hwnd: h, winW: max(w, 1), winH: max(hh, 1)}
	err := attempt(func() {
		d := query(g.dev, iidDXGIDevice)
		var adapter, f uintptr
		r := call(d, 7, ptr(&adapter))
		release(d)
		must("prikaz", r)
		id := iidDXGIFactory
		r = call(adapter, 6, ptr(&id), ptr(&f))
		release(adapter)
		must("prikaz", r)
		defer release(f)
		c := [12]uint32{uint32(s.winW), uint32(s.winH), 87, 0, 1, 0, 0x20, 2, 0, 4, 0, 0x800}
		must("prikaz", call(f, 15, g.dev, uintptr(h), ptr(&c), 0, 0, ptr(&s.chain)))
		call(f, 8, uintptr(h), 1|2) // no full screen on Alt+Enter
	})
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Screen) startDecoder(w, h int32) {
	release(s.last, s.lastTex, s.t)
	s.last, s.lastTex, s.t, s.n = 0, 0, 0, 0
	s.picW, s.picH = w, h
	cls, id := clsDecoder, iidTransform
	r, _, _ := pCoCreateInstance.Call(ptr(&cls), 0, 1, ptr(&id), ptr(&s.t))
	must("dekoder", r)
	var a uintptr
	if int32(call(s.t, 8, ptr(&a))) >= 0 {
		setNumber(a, attrLowLatency, 1)
		release(a)
	}
	m := s.g.manager()
	r = call(s.t, 23, 2, m)
	release(m)
	must("dekoder", r)
	in := mediaType(typeH264, w&^1, h&^1)
	defer release(in)
	must("dekoder", call(s.t, 15, 0, in, 0))
	s.chooseOutput()
	call(s.t, 23, 0x10000000, 0)
	call(s.t, 23, 0x10000003, 0)
}

func (s *Screen) chooseOutput() {
	for i := uintptr(0); ; i++ {
		var t uintptr
		must("dekoder", call(s.t, 14, 0, i, ptr(&t)))
		var sub guid
		k := mtSub
		call(t, 10, ptr(&k), ptr(&sub))
		ok := sub == typeNV12 && int32(call(s.t, 16, 0, t, 0)) >= 0
		release(t)
		if ok {
			return
		}
	}
}

// Show decodes one frame and puts it on the screen. fresh starts over with a
// picture of a new size.
func (s *Screen) Show(data []byte, w, h int32, fresh bool) error {
	return attempt(func() {
		if fresh || s.t == 0 {
			s.startDecoder(w, h)
		}
		var buf, to uintptr
		r, _, _ := pMFCreateMemoryBuffer.Call(uintptr(len(data)), ptr(&buf))
		must("dekoder", r)
		must("dekoder", call(buf, 3, ptr(&to), 0, 0))
		copy(unsafe.Slice(Ptr[byte](to), len(data)), data)
		call(buf, 4)
		call(buf, 6, uintptr(len(data)))
		in := sampleOf(buf, s.n)
		s.n++
		r = call(s.t, 24, 0, in, 0)
		release(in)
		must("dekoder", r)
		for {
			var o outputBuffer
			var status uint32
			r := uint32(call(s.t, 25, 0, 1, ptr(&o), ptr(&status)))
			release(o.events)
			if r == streamChange {
				release(o.sample)
				s.chooseOutput()
				continue
			}
			if r == needMore {
				release(o.sample)
				return
			}
			must("dekoder", uintptr(r))
			s.keep(o.sample)
			s.draw()
			s.Frames++
		}
	})
}

// keep remembers the newest decoded picture.
func (s *Screen) keep(sample uintptr) {
	release(s.lastTex, s.last)
	s.last, s.lastTex = sample, 0
	var buf uintptr
	must("dekoder", call(sample, 40, 0, ptr(&buf)))
	defer release(buf)
	d := query(buf, iidDXGIBuffer)
	defer release(d)
	id := iidTexture
	must("dekoder", call(d, 3, ptr(&id), ptr(&s.lastTex)))
	call(d, 4, ptr(&s.lastSlice))
	var desc [11]uint32
	call(s.lastTex, 10, ptr(&desc))
	s.texSize = size{int32(desc[0]), int32(desc[1])}
}

func (s *Screen) draw() {
	if s.lastTex == 0 {
		return
	}
	at := [2]size{s.texSize, {s.winW, s.winH}}
	if s.conv == nil || at != s.convAt {
		release(s.view)
		s.view = 0
		s.conv.close()
		s.conv = s.g.converter(at[0].W, at[0].H, at[1].W, at[1].H, colorYUV, colorRGB)
		s.convAt = at
	}
	if s.view == 0 {
		if s.back == 0 {
			id := iidTexture
			must("prikaz", call(s.chain, 9, 0, ptr(&id), ptr(&s.back)))
		}
		s.view = s.conv.target(s.back)
	}
	s.conv.convert(s.lastTex, s.lastSlice, Rect{0, 0, s.picW &^ 1, s.picH &^ 1}, s.view, Rect{0, 0, s.winW, s.winH})
	must("prikaz", call(s.chain, 8, 0, 0x200)) // at once, without waiting for the monitor
}

// Resize follows the window and draws the last picture again.
func (s *Screen) Resize(w, h int32) error {
	if w, h = max(w, 1), max(h, 1); w == s.winW && h == s.winH {
		return nil
	}
	return attempt(func() {
		release(s.view, s.back)
		s.view, s.back = 0, 0
		s.winW, s.winH = w, h
		must("prikaz", call(s.chain, 13, 0, uintptr(w), uintptr(h), 0, 0x800))
		s.draw()
	})
}

// Pixels returns what the screen shows, for tests.
func (s *Screen) Pixels() (bgra []byte, err error) {
	// The buffer changes hands when it is shown, so draw into a fresh one.
	var tex uintptr
	if err = attempt(func() {
		tex = s.g.texture(s.winW, s.winH, 87, 0x20)
		v := s.conv.target(tex)
		defer release(v)
		s.conv.convert(s.lastTex, s.lastSlice, Rect{0, 0, s.picW &^ 1, s.picH &^ 1}, v, Rect{0, 0, s.winW, s.winH})
	}); err != nil {
		return nil, err
	}
	defer release(tex)
	return s.g.Pixels(tex, s.winW, s.winH)
}

func (s *Screen) Close() {
	release(s.view, s.back, s.lastTex, s.last, s.t)
	s.conv.close()
	release(s.chain)
	*s = Screen{}
}

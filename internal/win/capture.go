package win

import (
	"errors"
	"fmt"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// The picture of one window, taken by Windows itself (Windows.Graphics.Capture)
// and kept on the graphics card all the way. Everything here is COM, called
// through tables of functions; the numbers are places in those tables.

var (
	combase = syscall.NewLazyDLL("combase.dll")
	d3d11   = syscall.NewLazyDLL("d3d11.dll")
	d3dcomp = syscall.NewLazyDLL("d3dcompiler_47.dll")
	dwmapi  = syscall.NewLazyDLL("dwmapi.dll")

	pRoInitialize           = combase.NewProc("RoInitialize")
	pRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	pWindowsCreateString    = combase.NewProc("WindowsCreateString")
	pWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
	pD3D11CreateDevice      = d3d11.NewProc("D3D11CreateDevice")
	pWinRTDevice            = d3d11.NewProc("CreateDirect3D11DeviceFromDXGIDevice")
	pD3DCompile             = d3dcomp.NewProc("D3DCompile")
	pDwmGetWindowAttribute  = dwmapi.NewProc("DwmGetWindowAttribute")
)

var (
	iidMultithread   = guid{0x9B7E4E00, 0x342C, 0x4106, [8]byte{0xA1, 0x9F, 0x4F, 0x27, 0x04, 0xF6, 0x89, 0xF0}}
	iidDXGIDevice    = guid{0x54EC77FA, 0x1377, 0x44E6, [8]byte{0x8C, 0x32, 0x88, 0xFD, 0x5F, 0x44, 0xC8, 0x4C}}
	iidWinRTDevice   = guid{0xA37624AB, 0x8D5F, 0x4650, [8]byte{0x9D, 0x3E, 0x9E, 0xAE, 0x3D, 0x9B, 0xC6, 0x70}}
	iidVideoDevice   = guid{0x10EC4D5B, 0x975A, 0x4689, [8]byte{0xB9, 0xE4, 0xD0, 0xAA, 0xC3, 0x0F, 0xE3, 0x33}}
	iidVideoContext  = guid{0x61F21C45, 0x3C0E, 0x4A74, [8]byte{0x9C, 0xEA, 0x67, 0x10, 0x0D, 0x9A, 0xD5, 0xE4}}
	iidTexture       = guid{0x6F15AAF2, 0xD208, 0x4E89, [8]byte{0x9A, 0xB4, 0x48, 0x95, 0x35, 0xD3, 0x4F, 0x9C}}
	iidItemInterop   = guid{0x3628E81B, 0x3CAC, 0x4C60, [8]byte{0xB7, 0xF4, 0x23, 0xCE, 0x0E, 0x0C, 0x33, 0x56}}
	iidCaptureItem   = guid{0x79C3F95B, 0x31F7, 0x4EC2, [8]byte{0xA4, 0x64, 0x63, 0x2E, 0xF5, 0xD3, 0x07, 0x60}}
	iidPoolStatics   = guid{0x589B103F, 0x6BBC, 0x5DF5, [8]byte{0xA9, 0x91, 0x02, 0xE2, 0x8B, 0x3B, 0x66, 0xD5}}
	iidSession2      = guid{0x2C39AE40, 0x7D2E, 0x5044, [8]byte{0x80, 0x4E, 0x8B, 0x67, 0x99, 0xD4, 0xCF, 0x9E}}
	iidClosable      = guid{0x30D5A829, 0x7FA4, 0x4026, [8]byte{0x83, 0xBB, 0xD7, 0x5B, 0xAE, 0x4E, 0xA9, 0x9E}}
	iidSurfaceAccess = guid{0xA9B3D012, 0x3DF2, 0x4EE3, [8]byte{0xB8, 0xD1, 0x86, 0x95, 0xF4, 0x57, 0xD3, 0xC1}}
	iidFrameArrived  = guid{0x51A947F7, 0x79CF, 0x5A3E, [8]byte{0xA3, 0xA5, 0x12, 0x89, 0xCF, 0xA6, 0xDF, 0xE8}}
	iidAgile         = guid{0x94EA2B94, 0xE9CC, 0x49E0, [8]byte{0xC0, 0xFF, 0xEE, 0x64, 0xCA, 0x8F, 0x5B, 0x90}}
)

// ---- calling safely ----

var (
	kept   [512]atomic.Pointer[byte]
	keptAt atomic.Uint32
)

// ptr passes the address of a variable to Windows. The variable moves to the
// heap, where it has a fixed place, and stays there for the next few hundred
// calls, although Go does not see that Windows still uses it.
//
//go:noinline
func ptr[T any](p *T) uintptr {
	kept[keptAt.Add(1)%uint32(len(kept))].Store((*byte)(unsafe.Pointer(p)))
	return uintptr(unsafe.Pointer(p))
}

type comError struct {
	what string
	code uint32
}

func (e comError) Error() string { return fmt.Sprintf("%s: 0x%08X", e.what, e.code) }

// must stops the attempt around it if a call has failed.
func must(what string, r uintptr) {
	if int32(r) < 0 {
		panic(comError{what, uint32(r)})
	}
}

// attempt turns the failure of a must inside f into an error.
func attempt(f func()) (err error) {
	defer func() {
		switch e := recover().(type) {
		case nil:
		case comError:
			err = e
		default:
			panic(e)
		}
	}()
	f()
	return nil
}

func release(objs ...uintptr) {
	for _, o := range objs {
		if o != 0 {
			call(o, 2)
		}
	}
}

func query(o uintptr, id guid) (out uintptr) {
	must("interfejs", call(o, 0, ptr(&id), ptr(&out)))
	return out
}

func factory(class string, id guid) (out uintptr) {
	u, _ := syscall.UTF16FromString(class)
	var s uintptr
	pWindowsCreateString.Call(ptr(&u[0]), uintptr(len(u)-1), ptr(&s))
	defer pWindowsDeleteString.Call(s)
	r, _, _ := pRoGetActivationFactory.Call(s, ptr(&id), ptr(&out))
	must(class, r)
	return out
}

func shut(o uintptr) {
	if o == 0 {
		return
	}
	var c uintptr
	id := iidClosable
	if int32(call(o, 0, ptr(&id), ptr(&c))) >= 0 {
		call(c, 6)
		release(c)
	}
}

// ---- the graphics card ----

// GPU is a connection to the graphics card.
type GPU struct {
	dev, ctx, wdev, vdev, vctx uintptr
	shader                     uintptr // compares two pictures
}

type size struct{ W, H int32 }

// StartCOM prepares the calling thread, which must be locked, for the objects of
// a GPU that was opened on another one.
func StartCOM() { pRoInitialize.Call(1) }

// OpenGPU must be called on a locked thread.
func OpenGPU() (*GPU, error) {
	g := &GPU{}
	return g, attempt(func() {
		pRoInitialize.Call(1)
		r, _, _ := pD3D11CreateDevice.Call(0, 1, 0, 0x20|0x800, 0, 0, 7, ptr(&g.dev), 0, ptr(&g.ctx)) // for windows and for video
		must("grafička karta", r)
		mt := query(g.ctx, iidMultithread)
		call(mt, 5, 1)
		release(mt)
		d := query(g.dev, iidDXGIDevice)
		var insp uintptr
		r, _, _ = pWinRTDevice.Call(d, ptr(&insp))
		must("WinRT", r)
		g.wdev = query(insp, iidWinRTDevice)
		release(d, insp)
		g.vdev, g.vctx = query(g.dev, iidVideoDevice), query(g.ctx, iidVideoContext)
	})
}

// FrameBounds is the part of a window that people see, without the invisible
// edges Windows adds for resizing. Captured pictures show exactly this part.
func FrameBounds(h HWND) Rect {
	var r Rect
	if hr, _, _ := pDwmGetWindowAttribute.Call(uintptr(h), 9, ptr(&r), unsafe.Sizeof(r)); hr != 0 || r.Right <= r.Left {
		return WindowRect(h)
	}
	return r
}

// ---- capturing ----

// Picture is one captured frame. It lies in a buffer that Windows wants back.
type Picture struct {
	frame, tex, view uintptr
	W, H             int32
}

func (p *Picture) Close() {
	if p != nil && p.frame != 0 {
		release(p.view, p.tex)
		shut(p.frame)
		release(p.frame)
		p.frame = 0
	}
}

// Capture watches one window.
type Capture struct {
	Arrived chan struct{} // a new picture may be waiting

	g                   *GPU
	item, pool, session uintptr
	token               int64
	handler             *frameHandler
	at                  size
	flag, flagView      uintptr // where the shader puts its answer
	answer              uintptr
}

type frameHandler struct {
	object
	came func()
}

// Capture starts watching a window. Windows refuses some of them, such as
// tooltips and windows that never become active.
func (g *GPU) Capture(h HWND) (*Capture, error) {
	c := &Capture{g: g, Arrived: make(chan struct{}, 1)}
	err := attempt(func() {
		f := factory("Windows.Graphics.Capture.GraphicsCaptureItem", iidItemInterop)
		id := iidCaptureItem
		r := call(f, 3, uintptr(h), ptr(&id), ptr(&c.item))
		release(f)
		must("ovaj prozor ne može da se prikaže", r)
		must("veličina", call(c.item, 7, ptr(&c.at)))
		if c.at.W <= 0 || c.at.H <= 0 {
			panic(comError{"prozor je van ekrana", 0x80070057})
		}
		f = factory("Windows.Graphics.Capture.Direct3D11CaptureFramePool", iidPoolStatics)
		r = call(f, 6, g.wdev, 87, 3, *(*uintptr)(unsafe.Pointer(&c.at)), ptr(&c.pool))
		release(f)
		must("slike", r)
		c.handler = &frameHandler{came: func() {
			select {
			case c.Arrived <- struct{}{}:
			default:
			}
		}}
		p := initObject(&c.handler.object, c.handler, frameTable(), iidFrameArrived, iidAgile)
		must("događaj", call(c.pool, 8, p, ptr(&c.token)))
		releaseObject(p) // Windows holds it now
		must("hvatanje", call(c.pool, 10, c.item, ptr(&c.session)))
		s := query(c.session, iidSession2)
		call(s, 7, 0) // without the cursor
		release(s)
		must("hvatanje", call(c.session, 6))
	})
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

var frameTable = onceTable(func() []uintptr {
	return table(func(this, sender, args uintptr) uintptr { Ptr[frameHandler](this).came(); return 0 })
})

func onceTable(f func() []uintptr) func() []uintptr {
	var p atomic.Pointer[[]uintptr]
	return func() []uintptr {
		if t := p.Load(); t != nil {
			return *t
		}
		t := f()
		p.CompareAndSwap(nil, &t)
		return *p.Load()
	}
}

// Next returns the newest picture, or nil if there is none. After a change of
// the window's size the pictures of the new size follow a moment later.
func (c *Capture) Next() (*Picture, error) {
	var frame uintptr
	for {
		var f uintptr
		if call(c.pool, 7, ptr(&f)); f == 0 {
			break
		}
		if frame != 0 {
			shut(frame)
			release(frame)
		}
		frame = f
	}
	if frame == 0 {
		return nil, nil
	}
	p := &Picture{frame: frame}
	err := attempt(func() {
		var now size
		must("veličina", call(frame, 8, ptr(&now)))
		if now.W < 1 || now.H < 1 {
			now = c.at
		}
		if now != c.at {
			c.at = now
			p.Close()
			p = nil
			must("nova veličina", call(c.pool, 6, c.g.wdev, 87, 3, *(*uintptr)(unsafe.Pointer(&now))))
			return
		}
		var surface uintptr
		must("slika", call(frame, 6, ptr(&surface)))
		access := query(surface, iidSurfaceAccess)
		id := iidTexture
		r := call(access, 3, ptr(&id), ptr(&p.tex))
		release(access, surface)
		must("slika", r)
		p.W, p.H = now.W, now.H
	})
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (c *Capture) Close() {
	if c.pool != 0 && c.token != 0 {
		call(c.pool, 9, uintptr(c.token))
	}
	shut(c.session)
	shut(c.pool)
	release(c.session, c.pool, c.item, c.flagView, c.flag, c.answer)
	c.session, c.pool, c.item = 0, 0, 0
}

// ---- comparing ----

// Windows hands out pictures sixty times a second even when nothing in the
// window has changed. The graphics card finds that out much more cheaply than
// the processor, and nothing has to be copied.
const compareShader = `Texture2D<float4> a : register(t0); Texture2D<float4> b : register(t1); RWByteAddressBuffer o : register(u0);
[numthreads(8, 8, 1)] void main(uint3 i : SV_DispatchThreadID) { if (any(a[i.xy] != b[i.xy])) o.Store(0, 1); }`

func (g *GPU) compile(source string) (shader uintptr) {
	src, entry, target := []byte(source), append([]byte("main"), 0), append([]byte("cs_5_0"), 0)
	var code, errs uintptr
	r, _, _ := pD3DCompile.Call(ptr(&src[0]), uintptr(len(src)), 0, 0, 0, ptr(&entry[0]), ptr(&target[0]), 1<<15, 0, ptr(&code), ptr(&errs))
	release(errs)
	must("poređenje slika", r)
	defer release(code)
	must("poređenje slika", call(g.dev, 18, call(code, 3), call(code, 4), 0, ptr(&shader)))
	return shader
}

// Same reports whether two pictures of this window are equal.
func (c *Capture) Same(p, q *Picture) (same bool, err error) {
	if p == nil || q == nil || p.W != q.W || p.H != q.H {
		return false, nil
	}
	err = attempt(func() {
		g := c.g
		if g.shader == 0 {
			g.shader = g.compile(compareShader)
		}
		if c.flag == 0 {
			d := [6]uint32{16, 0, 0x80, 0, 0x20, 0} // raw buffer that shaders write
			must("poređenje slika", call(g.dev, 3, ptr(&d), 0, ptr(&c.flag)))
			v := [5]uint32{39, 1, 0, 4, 1} // R32_TYPELESS, buffer, raw
			must("poređenje slika", call(g.dev, 8, c.flag, ptr(&v), ptr(&c.flagView)))
			d = [6]uint32{16, 3, 0, 0x20000, 0, 0} // the processor reads this one
			must("poređenje slika", call(g.dev, 3, ptr(&d), 0, ptr(&c.answer)))
		}
		for _, x := range []*Picture{p, q} {
			if x.view == 0 {
				must("poređenje slika", call(g.dev, 7, x.tex, 0, ptr(&x.view)))
			}
		}
		zero := [4]uint32{}
		call(g.ctx, 51, c.flagView, ptr(&zero))
		views, none := [2]uintptr{p.view, q.view}, [2]uintptr{}
		call(g.ctx, 69, g.shader, 0, 0)
		call(g.ctx, 67, 0, 2, ptr(&views))
		call(g.ctx, 68, 0, 1, ptr(&c.flagView), 0)
		call(g.ctx, 41, uintptr(p.W+7)/8, uintptr(p.H+7)/8, 1)
		call(g.ctx, 67, 0, 2, ptr(&none))
		call(g.ctx, 68, 0, 1, ptr(&none), 0)
		call(g.ctx, 47, c.answer, c.flag)
		var m mapped
		must("poređenje slika", call(g.ctx, 14, c.answer, 0, 1, 0, ptr(&m)))
		same = *Ptr[uint32](m.data) == 0
		call(g.ctx, 15, c.answer, 0)
	})
	return same, err
}

type mapped struct {
	data       uintptr
	row, depth uint32
}

// Pixels copies a picture to the processor's memory, for tests.
func (g *GPU) Pixels(tex uintptr, w, h int32) (bgra []byte, err error) {
	err = attempt(func() {
		d := [11]uint32{uint32(w), uint32(h), 1, 1, 87, 1, 0, 3, 0, 0x20000, 0}
		var t uintptr
		must("kopija", call(g.dev, 5, ptr(&d), 0, ptr(&t)))
		defer release(t)
		box := [6]uint32{0, 0, 0, uint32(w), uint32(h), 1}
		call(g.ctx, 46, t, 0, 0, 0, 0, tex, 0, ptr(&box))
		var m mapped
		must("kopija", call(g.ctx, 14, t, 0, 1, 0, ptr(&m)))
		for y := range int(h) {
			bgra = append(bgra, unsafe.Slice(Ptr[byte](m.data+uintptr(y)*uintptr(m.row)), w*4)...)
		}
		call(g.ctx, 15, t, 0)
	})
	return bgra, err
}

var errNoVideo = errors.New("grafička karta ovog računara ne ume da obradi sliku prozora")

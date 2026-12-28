package win

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// These tests film a window of their own, which stays behind all the others and
// never takes the focus. They do not touch the mouse.

const (
	filmW, filmH = 1600, 900
	filmMsgDraw  = WM_APP + 9
)

var pFillRect, pSolidBrush = user32.NewProc("FillRect"), gdi32.NewProc("CreateSolidBrush")

// film opens a window that shows moving text on demand, with four large
// coloured squares in its corners.
func film(t *testing.T, title string, class string, w, h int32) HWND {
	t.Helper()
	ready := make(chan HWND)
	go func() {
		runtime.LockOSThread()
		n := 0
		proc := syscall.NewCallback(func(h, m, wp, lp uintptr) uintptr {
			if m == filmMsgDraw {
				n++
				dc, _, _ := pGetDC.Call(h)
				defer pReleaseDC.Call(h, dc)
				r := WindowRect(HWND(h))
				for y := range (r.Bottom - r.Top) / 18 {
					s := syscall.StringToUTF16(fmt.Sprintf("red %d prevlačenje prozora %x na drugi računar, slova su oštra %d   ", int(y)+n, (int(y)+n)*7919, n))
					pTextOut.Call(dc, 210, uintptr(y*18), uintptr(unsafe.Pointer(&s[0])), uintptr(len(s)-1))
				}
				for i, c := range filmColors {
					b, _, _ := pSolidBrush.Call(uintptr(c[0]) | uintptr(c[1])<<8 | uintptr(c[2])<<16)
					sq := Rect{0, int32(i) * 100, 200, int32(i)*100 + 100}
					pFillRect.Call(dc, uintptr(unsafe.Pointer(&sq)), b)
					pDeleteObject.Call(b)
				}
				return 0
			}
			return DefProc(h, m, wp, lp)
		})
		Class(class, proc)
		hw := Create(0, class, title, 0x80000000, 100, 60, w, h, 0)
		SetPos(hw, 1, 0, 0, 0, 0, 0x1|0x2|0x10|0x40) // at the bottom, not active
		ready <- hw
		Loop()
	}()
	h2 := <-ready
	t.Cleanup(func() { Post(h2, WM_CLOSE, 0, 0) })
	Post(h2, filmMsgDraw, 0, 0)
	time.Sleep(100 * time.Millisecond)
	return h2
}

var filmColors = [][3]byte{{255, 90, 31}, {47, 155, 255}, {20, 20, 20}, {250, 250, 250}}

func middle(v []time.Duration) string {
	if len(v) == 0 {
		return "-"
	}
	slices.Sort(v)
	return fmt.Sprintf("%.1f ms, 95%% %.1f ms", float64(v[len(v)/2])/1e6, float64(v[len(v)*95/100])/1e6)
}

func processTime() time.Duration {
	var a, b, k, u syscall.Filetime
	p, _ := syscall.GetCurrentProcess()
	syscall.GetProcessTimes(p, &a, &b, &k, &u)
	return time.Duration(k.HighDateTime)<<32*100 + time.Duration(k.LowDateTime)*100 + time.Duration(u.HighDateTime)<<32*100 + time.Duration(u.LowDateTime)*100
}

// TestPictureTravels films a window, sends the film through H.264 and shows it
// in another window, and measures how long that takes.
func TestPictureTravels(t *testing.T) {
	DPIAware()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	PreciseTimer(true)
	defer PreciseTimer(false)
	g, err := OpenGPU()
	if err != nil {
		t.Skip("no graphics card: ", err)
	}
	h := film(t, "CSFilm", "CrosShareFilm", filmW, filmH)
	c, err := g.Capture(h)
	if err != nil {
		t.Skip("cannot capture: ", err)
	}
	defer c.Close()

	type packet struct {
		data  []byte
		begun time.Time
		made  time.Time
	}
	packets := make(chan packet, 64)
	begun := make(chan time.Time, 64)
	opening := time.Now()
	e, err := g.NewEncoder(filmW, filmH, 80, func(b []byte) { packets <- packet{b, <-begun, time.Now()} })
	if err != nil {
		t.Skip("cannot encode: ", err)
	}
	defer e.Close()
	t.Logf("encoder opened in %v, software %v", time.Since(opening).Round(time.Millisecond), e.soft)

	type shown struct {
		encode, decode, total []time.Duration
		bytes                 int
		pixels                []byte
		err                   error
	}
	result := make(chan shown)
	go func() { // the other computer
		runtime.LockOSThread()
		var r shown
		defer func() { result <- r }()
		g2, err := OpenGPU()
		if err != nil {
			r.err = err
			return
		}
		Class("CrosShareShow", syscall.NewCallback(DefProc))
		w := Create(0, "CrosShareShow", "CSShow", 0x80000000, 100, 60, filmW, filmH, 0)
		SetPos(w, 1, 0, 0, 0, 0, 0x1|0x2|0x10|0x40)
		s, err := g2.NewScreen(w, filmW, filmH)
		if err != nil {
			r.err = err
			return
		}
		defer s.Close()
		n := 0
		for p := range packets {
			start := time.Now()
			if r.err = s.Show(p.data, filmW, filmH, n == 0); r.err != nil {
				return
			}
			if n++; s.Frames < n {
				r.err = fmt.Errorf("%d frames went in, %d came out", n, s.Frames)
				return
			}
			if n > 5 {
				r.encode = append(r.encode, p.made.Sub(p.begun))
				r.decode = append(r.decode, time.Since(start))
				r.total = append(r.total, time.Since(p.begun))
			}
			r.bytes += len(p.data)
		}
		r.pixels, r.err = s.Pixels()
	}()

	var last *Picture
	var compare []time.Duration
	arrived, same := 0, 0
	step := func(until time.Duration, moving bool) {
		tick := time.NewTicker(time.Second / 60)
		defer tick.Stop()
		for end := time.Now().Add(until); time.Now().Before(end); {
			select {
			case <-tick.C:
				if moving {
					Post(h, filmMsgDraw, 0, 0)
				}
				continue
			case <-c.Arrived:
			}
			at := time.Now()
			p, err := c.Next()
			if err != nil {
				t.Fatal(err)
			}
			if p == nil {
				continue
			}
			arrived++
			equal, err := c.Same(p, last)
			if err != nil {
				t.Fatal(err)
			}
			compare = append(compare, time.Since(at))
			if equal {
				same++
				p.Close()
				continue
			}
			last.Close()
			last = p
			<-e.Ready
			begun <- at
			if err := e.Encode(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	busy, start := processTime(), time.Now()
	step(1500*time.Millisecond, true)
	moving, sent := arrived, arrived-same
	used := processTime() - busy
	t.Logf("moving: %d pictures, %d sent, CPU %.1f%% of one core for both ends", moving, sent, 100*used.Seconds()/time.Since(start).Seconds())
	time.Sleep(50 * time.Millisecond)
	arrived, same, busy, start = 0, 0, processTime(), time.Now()
	step(1200*time.Millisecond, false)
	used = processTime() - busy
	t.Logf("still: %d pictures, %d sent, CPU %.1f%% of one core", arrived, arrived-same, 100*used.Seconds()/time.Since(start).Seconds())
	if arrived-same > 3 {
		t.Errorf("%d equal pictures were sent", arrived-same)
	}
	want, err := g.Pixels(last.tex, filmW, filmH)
	if err != nil {
		t.Fatal(err)
	}
	last.Close()
	time.Sleep(200 * time.Millisecond)
	close(packets)
	r := <-result
	if r.err != nil {
		t.Fatal(r.err)
	}
	t.Logf("compare %s; encode %s; decode and show %s; all %s; %.1f Mbit/s", middle(compare), middle(r.encode), middle(r.decode), middle(r.total), float64(r.bytes)*8/1e6/1.5)
	var off, count int
	for i := range want {
		if i%4 != 3 {
			d := int(want[i]) - int(r.pixels[i])
			off, count = off+max(d, -d), count+1
		}
	}
	t.Logf("average difference %.2f of 255", float64(off)/float64(count))
	for i, col := range filmColors {
		at := ((i*100+50)*filmW + 100) * 4
		for j := range 3 {
			if d := int(r.pixels[at+2-j]) - int(col[j]); d > 6 || d < -6 {
				t.Errorf("colour %v arrived as %v", col, r.pixels[at:at+3])
				break
			}
		}
	}
	if len(r.total) < 40 {
		t.Errorf("only %d pictures arrived", len(r.total))
	}
	if f := os.Getenv("CROSSHARE_PICTURE"); f != "" {
		os.WriteFile(f+"/film.bgra", r.pixels, 0o600)
	}
}

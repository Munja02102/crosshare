package main

import (
	"math"
	"time"

	"crosshare/internal/win"
)

// "Look here": while somebody holds Ctrl+Alt+A, circles in their colour run out
// from their mouse, on the screen the mouse is on. Nothing is drawn and no timer
// runs at any other time.

const (
	circleReach = 62                     // pixels, at 96 dpi; a hint, not a target
	circleTurn  = 900 * time.Millisecond // from the mouse to the rim
	circleCount = 2
	circleFade  = 260 * time.Millisecond // after the key goes up
)

type circles struct {
	hwnd  win.HWND
	size  int
	far   []uint16 // distance of every pixel from the middle, in quarters
	px    []byte
	color [3]byte
	on    bool // drawn now
	start time.Time
	ended time.Time // when the key went up
}

func newCircles(h win.HWND) *circles { return &circles{hwnd: h} }

// show starts the circles. They stop by themselves in step.
func (c *circles) show(want bool, at win.Point, color [3]byte) {
	if want && !c.on {
		if c.far == nil {
			c.measure(2 * circleReach * win.SystemDPI() / 96)
		}
		c.on, c.start, c.ended, c.color = true, time.Now(), time.Time{}, color
		c.step(true, at)
		win.Timer(c.hwnd, 10) // Windows makes it about 16
	} else if c.on {
		c.move(at)
	}
}

func (c *circles) move(at win.Point) {
	half := int32(c.size / 2)
	win.SetPos(c.hwnd, win.Topmost, at.X-half, at.Y-half, 0, 0, win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
}

func (c *circles) step(want bool, at win.Point) {
	if !c.on {
		return
	}
	now, light := time.Now(), 1.0
	if want {
		c.ended = time.Time{}
	} else {
		if c.ended.IsZero() {
			c.ended = now
		}
		if light = 1 - float64(now.Sub(c.ended))/float64(circleFade); light <= 0 {
			c.on = false
			win.StopTimer(c.hwnd)
			win.Show(c.hwnd, 0)
			c.far, c.px = nil, nil
			return
		}
	}
	c.draw(now.Sub(c.start), light)
	win.SetLayered(c.hwnd, int32(c.size), int32(c.size), c.px)
	c.move(at)
}

func (c *circles) measure(size int) {
	c.size, c.far, c.px = size, make([]uint16, size*size), make([]byte, size*size*4)
	m := float64(size) / 2
	for y := range size {
		for x := range size {
			c.far[y*size+x] = uint16(min(4*math.Hypot(float64(x)+.5-m, float64(y)+.5-m), 65535))
		}
	}
}

// draw works out the colour for each distance once, and then only looks it up.
func (c *circles) draw(t time.Duration, light float64) {
	k := float64(c.size) / (2 * circleReach)
	rim := float64(c.size)/2 - 2
	look := make([][4]byte, 4*c.size)
	for i := range look {
		d := float64(i) / 4
		var rgb [3]float64
		alpha := 0.0
		for n := range circleCount {
			age := float64(t)/float64(circleTurn) - float64(n)/circleCount
			if age < 0 {
				continue // it has not left yet
			}
			_, age = math.Modf(age)
			out := 1 - (1-age)*(1-age) // quick at first
			r := (9 + (rim/k-13)*out) * k
			thick := (6.5 - 3*age) * k
			a := min(max(thick/2+.5-math.Abs(d-r), 0), 1) * min((1-age)*2.2, 1)
			if a <= 0 {
				continue
			}
			// A thin light edge keeps it visible on a ground of the same colour.
			w := min(max(math.Abs(d-r)-(thick/2-1.2*k)+.5, 0), 1)
			for j := range rgb {
				v := float64(c.color[j])*(1-w) + 255*w
				rgb[j] = v*a + rgb[j]*(1-a)
			}
			alpha = a + alpha*(1-a)
		}
		look[i] = [4]byte{byte(rgb[2] * light), byte(rgb[1] * light), byte(rgb[0] * light), byte(255 * alpha * light)}
	}
	for i, d := range c.far {
		copy(c.px[i*4:i*4+4], look[min(int(d), len(look)-1)][:])
	}
}

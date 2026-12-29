package main

import (
	"math"

	"crosshare/internal/win"
)

// canvas is a picture for a layered window: premultiplied BGRA. Shapes are given
// as the distance from their edge, negative inside, which makes smooth edges easy.
type canvas struct {
	w, h int
	px   []byte
}

type distance func(x, y float64) float64

func newCanvas(w, h int) *canvas { return &canvas{w, h, make([]byte, w*h*4)} }

// fill paints a shape that lies between the given corners. clip may be nil.
func (c *canvas) fill(x0, y0, x1, y1 float64, d, clip distance, col [3]byte) {
	for y := max(int(y0)-1, 0); y < min(int(y1)+2, c.h); y++ {
		for x := max(int(x0)-1, 0); x < min(int(x1)+2, c.w); x++ {
			fx, fy := float64(x)+.5, float64(y)+.5
			a := 1.0
			if clip != nil { // first, because a clip is usually simpler
				a = min(max(.5-clip(fx, fy), 0), 1)
			}
			if a > 0 {
				a *= min(max(.5-d(fx, fy), 0), 1)
			}
			if a > 0 {
				c.dot(x, y, col, a)
			}
		}
	}
}

func (c *canvas) dot(x, y int, col [3]byte, a float64) {
	p := c.px[(y*c.w+x)*4:]
	for i := range 3 {
		p[i] = byte(float64(col[2-i])*a + float64(p[i])*(1-a) + .5)
	}
	p[3] = byte(255*a + float64(p[3])*(1-a) + .5)
}

func roundRect(x, y, w, h, r float64) distance {
	return func(px, py float64) float64 {
		dx, dy := math.Abs(px-x-w/2)-w/2+r, math.Abs(py-y-h/2)-h/2+r
		return math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - r
	}
}

// round paints a rectangle with round corners. Only its edge needs the distance;
// the inside is all one colour.
func (c *canvas) round(x, y, w, h, r float64, col [3]byte) {
	d := roundRect(x, y, w, h, r)
	for py := max(int(y)-1, 0); py < min(int(y+h)+2, c.h); py++ {
		fy := float64(py) + .5
		from, to := 0, 0 // the solid part of this row
		if fy > y+1 && fy < y+h-1 {
			in := 1.0
			if fy < y+r || fy > y+h-r {
				in = r + 1
			}
			from, to = max(int(math.Ceil(x+in)), 0), min(int(x+w-in), c.w)
		}
		for px := max(int(x)-1, 0); px < min(int(x+w)+2, c.w); px++ {
			if px == from && to > from {
				row := c.px[(py*c.w+from)*4 : (py*c.w+to)*4]
				for i := 0; i < len(row); i += 4 {
					row[i], row[i+1], row[i+2], row[i+3] = col[2], col[1], col[0], 255
				}
				px = to - 1
				continue
			}
			if a := min(max(.5-d(float64(px)+.5, fy), 0), 1); a > 0 {
				c.dot(px, py, col, a)
			}
		}
	}
}

// polygon is the distance from the edge of a closed line.
func polygon(pts [][2]float64) distance {
	return func(x, y float64) float64 {
		best, in := math.Inf(1), false
		for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
			a, b := pts[i], pts[j]
			dx, dy := b[0]-a[0], b[1]-a[1]
			t := min(max(((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy), 0), 1)
			ex, ey := x-a[0]-t*dx, y-a[1]-t*dy
			best = min(best, ex*ex+ey*ey)
			if (a[1] > y) != (b[1] > y) && x < dx*(y-a[1])/dy+a[0] {
				in = !in
			}
		}
		if in {
			return -math.Sqrt(best)
		}
		return math.Sqrt(best)
	}
}

var arrowShape = [][2]float64{{0, 0}, {0, 17}, {4, 13.2}, {6.8, 19.6}, {9.6, 18.4}, {6.9, 12.2}, {12.2, 12.2}}

// arrow draws a mouse. Its light edge may be left out with edge = 0.
func (c *canvas) arrow(x, y, k, edge float64, col [3]byte) {
	pts := make([][2]float64, len(arrowShape))
	for i, p := range arrowShape {
		pts[i] = [2]float64{x + p[0]*k, y + p[1]*k}
	}
	d := polygon(pts)
	if edge > 0 {
		c.fill(x-edge, y-edge, x+12.2*k+edge, y+19.6*k+edge, func(x, y float64) float64 { return d(x, y) - edge }, nil, white)
	}
	c.fill(x, y, x+12.2*k, y+19.6*k, d, nil, col)
}

// The two faces of the program: signs for everything large, the ordinary
// Windows letters for the rest.
const (
	faceSign = "Bahnschrift SemiBold Condensed"
	faceText = "Segoe UI Semibold"
)

type textKey struct {
	text, face string
	size       int
}

type textMask struct {
	w, h  int
	cover []byte
}

// texts keeps drawn text, because a picture that moves needs it many times.
type texts map[textKey]textMask

func (t texts) get(text, face string, size int) textMask {
	k := textKey{text, face, size}
	m, ok := t[k]
	if !ok {
		if len(t) > 300 {
			clear(t)
		}
		m.w, m.h, m.cover = win.TextMask(text, face, size)
		t[k] = m
	}
	return m
}

// text writes one line, smaller if it would be wider than room, and returns its
// width. align is 0 for left, .5 for the middle and 1 for right.
func (c *canvas) text(t texts, x, y float64, s, face string, size, room, align float64, col [3]byte) float64 {
	m := t.get(s, face, int(size+.5))
	for float64(m.w) > room && size > 9 {
		size = max(min(size-1, size*room/float64(m.w)), 9)
		m = t.get(s, face, int(size))
	}
	x0, y0 := int(x-float64(m.w)*align+.5), int(y+.5)
	for ty := range m.h {
		for tx := range m.w {
			if a := m.cover[ty*m.w+tx]; a > 0 && x0+tx >= 0 && x0+tx < c.w && y0+ty >= 0 && y0+ty < c.h {
				c.dot(x0+tx, y0+ty, col, float64(a)/255)
			}
		}
	}
	return float64(m.w)
}

func mixColor(a, b [3]byte, part float64) (c [3]byte) {
	for i := range c {
		c[i] = byte(float64(a[i])*part + float64(b[i])*(1-part) + .5)
	}
	return c
}

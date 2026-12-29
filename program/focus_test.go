package main

import (
	"testing"
	"time"

	"crosshare/internal/win"
)

// Whose window is it after a click? A slow window must not lose its person.
func TestClickOnABusyWindow(t *testing.T) {
	const old, clicked, other = win.HWND(1), win.HWND(2), win.HWND(3)
	start := time.Now()
	// at changes what is in front after a while.
	at := func(after time.Duration, then win.HWND) func() win.HWND {
		return func() win.HWND {
			if time.Since(start) >= after {
				return then
			}
			return old
		}
	}
	// reads answers once the window is no longer busy.
	reads := func(after time.Duration) func(win.HWND, time.Duration) bool {
		return func(h win.HWND, limit time.Duration) bool {
			if h != clicked {
				t.Error("the wrong window was asked")
			}
			left := after - time.Since(start)
			time.Sleep(max(min(left, limit), 0))
			return left <= limit
		}
	}
	const ms = time.Millisecond
	for name, c := range map[string]struct {
		front func() win.HWND
		read  func(win.HWND, time.Duration) bool
		want  win.HWND
		most  time.Duration
	}{
		"came at once":            {at(0, clicked), nil, 0, 5 * ms},
		"another window came":     {at(0, other), nil, 0, 5 * ms}, // a click that starts something
		"came after a moment":     {at(30*ms, clicked), reads(30 * ms), 0, 60 * ms},
		"came just after reading": {at(38*ms, clicked), reads(30 * ms), 0, 70 * ms},
		"still busy":              {at(time.Hour, clicked), reads(time.Hour), clicked, 130 * ms},
		"nothing in front meanwhile": {func() win.HWND {
			if time.Since(start) < 40*ms {
				return 0
			}
			return clicked
		}, reads(35 * ms), 0, 70 * ms},
		"nothing in front for long": {func() win.HWND { return 0 }, reads(20 * ms), clicked, 60 * ms},
		"nothing in front, busy":    {func() win.HWND { return 0 }, reads(time.Hour), clicked, 130 * ms},
		"does not want to be front": {at(time.Hour, clicked), reads(0), 0, 40 * ms},
	} {
		start = time.Now()
		if got := awaitClick(old, clicked, 100*ms, c.front, c.read); got != c.want {
			t.Errorf("%s: %d, not %d", name, got, c.want)
		}
		if d := time.Since(start); d > c.most+30*ms {
			t.Errorf("%s: the other person waited %v", name, d)
		}
	}
	if awaitClick(clicked, clicked, time.Second, func() win.HWND { return clicked }, nil) != 0 {
		t.Error("a click in the window that is in front already")
	}
}

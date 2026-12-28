// probe measures whether two people can type into two windows at once by moving
// the focus back and forth. It only types into windows it opened itself.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"crossshare/internal/win"
)

var repeat int

func main() {
	child := flag.String("window", "", "internal: open one test window with this title")
	x := flag.Int("x", 100, "")
	flag.IntVar(&repeat, "repeat", 0, "only repeat Notepad + each browser this many times")
	flag.Parse()
	runtime.LockOSThread()
	win.DPIAware()
	if *child != "" {
		testWindow(*child, int32(*x))
		return
	}
	run()
}

func testWindow(title string, x int32) {
	var edit win.HWND
	proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		switch m {
		case 0x0007: // WM_SETFOCUS
			if edit != 0 {
				win.Focus(edit)
			}
			return 0
		case win.WM_DESTROY:
			os.Exit(0)
		}
		return win.DefProc(h, m, w, l)
	})
	win.Class("CrossShareProbe", proc)
	h := win.Create(0, "CrossShareProbe", title, 0x10CF0000, x, 150, 600, 300, 0)
	edit = win.Create(0, "EDIT", "", 0x50200044, 0, 0, 580, 250, h)
	win.Loop()
}

type target struct {
	name string
	hwnd win.HWND
	read func() string
	wipe func()
}

func waitWindow(match func(win.HWND) bool) win.HWND {
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		for _, h := range win.Windows() {
			if match(h) {
				return h
			}
		}
	}
	return 0
}

func run() {
	old := win.ForegroundLockTimeout()
	fmt.Println("foreground lock timeout:", old, "ms")
	fmt.Println("timeout cleared:", win.SetForegroundLockTimeout(0), "now", win.ForegroundLockTimeout())
	defer win.SetForegroundLockTimeout(old)
	original := win.Foreground()
	defer func() { win.Activate(original, time.Second) }()

	self, _ := os.Executable()
	tmp, _ := os.MkdirTemp("", "crossshare-probe-")
	defer os.RemoveAll(tmp)
	var procs []*exec.Cmd
	defer func() {
		for _, p := range procs {
			p.Process.Kill()
			p.Wait()
		}
		time.Sleep(500 * time.Millisecond)
	}()
	start := func(name string, args ...string) *exec.Cmd {
		c := exec.Command(name, args...)
		if err := c.Start(); err != nil {
			fmt.Println("cannot start", name, err)
			return nil
		}
		procs = append(procs, c)
		return c
	}

	editTarget := func(name string, h win.HWND) target {
		e := func() win.HWND { return win.Child(h, "Edit") }
		return target{name, h, func() string { return win.ControlText(e()) }, func() { win.SetControlText(e(), "") }}
	}
	var ts []target
	for i, n := range []string{"ProbeA", "ProbeB"} {
		start(self, "-window", n, "-x", fmt.Sprint(60+i*640))
	}
	notepad := start("notepad.exe")
	type browser struct{ name, path string }
	var browsers []browser
	for _, b := range []browser{
		{"Chrome", `C:\Program Files\Google\Chrome\Application\chrome.exe`},
		{"Edge", `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`},
	} {
		if _, err := os.Stat(b.path); err != nil {
			fmt.Println(b.name, "not installed")
			continue
		}
		page := filepath.Join(tmp, b.name+".html")
		os.WriteFile(page, []byte(`<title>CSP`+b.name+`=</title><textarea id=t autofocus style="width:90%;height:80%"></textarea><script>
let t=document.getElementById('t');t.focus();t.oninput=()=>{if(t.value.endsWith('~'))t.value='';document.title='CSP`+b.name+`='+t.value}</script>`), 0o600)
		start(b.path, "--user-data-dir="+filepath.Join(tmp, b.name), "--no-first-run", "--no-default-browser-check", "--window-size=700,400", "--app=file:///"+filepath.ToSlash(page))
		browsers = append(browsers, b)
	}
	for _, n := range []string{"ProbeA", "ProbeB"} {
		if h := waitWindow(func(h win.HWND) bool { return win.Title(h) == n }); h != 0 {
			ts = append(ts, editTarget(n, h))
		}
	}
	if c := notepad; c != nil {
		h := waitWindow(func(h win.HWND) bool { _, p := win.WindowThread(h); return p == uint32(c.Process.Pid) })
		if h != 0 && win.Child(h, "Edit") != 0 {
			ts = append(ts, editTarget("Notepad", h))
		} else {
			fmt.Println("notepad window not found")
		}
	}
	time.Sleep(1500 * time.Millisecond)
	for _, b := range browsers {
		h := waitWindow(func(h win.HWND) bool { return strings.HasPrefix(win.Title(h), "CSP"+b.name+"=") })
		if h == 0 {
			fmt.Println(b.name, "window not found")
			continue
		}
		ts = append(ts, target{b.name, h, func() string {
			s := strings.TrimPrefix(win.Title(h), "CSP"+b.name+"=")
			return strings.Split(s, " - ")[0]
		}, func() {
			win.Activate(h, time.Second)
			win.Send(win.Unicode('~', false, win.Tag), win.Unicode('~', true, win.Tag))
			win.Drain(200 * time.Millisecond)
		}})
	}
	if len(ts) < 2 {
		fmt.Println("not enough windows")
		return
	}
	for r := 0; r < repeat; r++ {
		for _, b := range ts[3:] {
			pair(ts[2], b, true)
		}
	}
	if repeat > 0 {
		return
	}
	for i := 1; i < len(ts); i++ {
		pair(ts[0], ts[i], true)
	}
	if len(ts) > 3 {
		pair(ts[2], ts[3], true)
	}
	fmt.Println("\nbackground WM_CHAR (no focus change):")
	for _, t := range ts[1:] {
		t.wipe()
		win.Activate(ts[0].hwnd, time.Second)
		dst := t.hwnd
		if e := win.Child(t.hwnd, "Edit"); e != 0 {
			dst = e
		} else if e := win.Child(t.hwnd, "Chrome_RenderWidgetHostHWND"); e != 0 {
			dst = e
		}
		for _, c := range "hello" {
			win.Post(dst, win.WM_CHAR, uintptr(c), 1)
		}
		time.Sleep(400 * time.Millisecond)
		fmt.Printf("  %-8s %q\n", t.name, t.read())
	}
}

const textA = "thequickbrownfoxjumpsoverthelazydog"
const textB = "0123456789012345678901234567890123456"

// pair alternates one letter to a and one digit to b, the worst case.
func pair(a, b target, drain bool) {
	a.wipe()
	b.wipe()
	time.Sleep(200 * time.Millisecond)
	var swaps, acts []time.Duration
	fails, undrained := 0, 0
	typeTo := func(t target, c byte) {
		t0 := time.Now()
		if !win.Activate(t.hwnd, 100*time.Millisecond) {
			fails++
			return
		}
		acts = append(acts, time.Since(t0))
		win.Send(win.Unicode(uint16(c), false, win.Tag), win.Unicode(uint16(c), true, win.Tag))
		if drain && !win.Drain(100*time.Millisecond) {
			undrained++
		}
		swaps = append(swaps, time.Since(t0))
	}
	n := min(len(textA), len(textB))
	for i := 0; i < n; i++ {
		typeTo(a, textA[i])
		typeTo(b, textB[i])
	}
	time.Sleep(500 * time.Millisecond)
	ga, gb := a.read(), b.read()
	verdict := "OK"
	if ga != textA[:n] || gb != textB[:n] {
		verdict = fmt.Sprintf("WRONG\n    a=%q\n    b=%q", ga, gb)
	}
	sort.Slice(swaps, func(i, j int) bool { return swaps[i] < swaps[j] })
	sort.Slice(acts, func(i, j int) bool { return acts[i] < acts[j] })
	if len(swaps) == 0 {
		fmt.Printf("%s + %s: focus never changed\n", a.name, b.name)
		return
	}
	fmt.Printf("%-8s + %-8s drain=%-5v activate=%v total=%v p95=%v max=%v fails=%d undrained=%d %s\n", a.name, b.name, drain, acts[len(acts)/2].Round(10*time.Microsecond),
		swaps[len(swaps)/2].Round(10*time.Microsecond), swaps[len(swaps)*95/100].Round(10*time.Microsecond), swaps[len(swaps)-1].Round(10*time.Microsecond), fails, undrained, verdict)
}

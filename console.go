package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"sync"

	"crossshare/internal/win"
)

// The program itself has no window. The console is a second copy of the program
// that only shows messages, so closing it with X does not stop CrossShare.
// Messages go to it over a pipe, and Ctrl+C comes back over another one.

const (
	keepLines   = 500
	stopCommand = "stop"
)

type console struct {
	stop func()

	mu    sync.Mutex
	lines [][]byte
	out   chan []byte // to the open window, or nil
	cmd   *exec.Cmd
}

// Write implements io.Writer for the log. It never waits for the window, which
// pauses while somebody selects text in it.
func (c *console) Write(p []byte) (int, error) {
	line := append([]byte(nil), p...)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, line)
	if len(c.lines) > keepLines {
		c.lines = c.lines[1:]
	}
	if c.out != nil {
		select {
		case c.out <- line:
		default:
		}
	}
	return len(p), nil
}

// open shows the console, or brings it back to the front.
func (c *console) open() error {
	c.close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "-viewer")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	back, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	out := make(chan []byte, 2*keepLines)
	c.mu.Lock()
	for _, l := range c.lines {
		out <- l
	}
	c.out, c.cmd = out, cmd
	c.mu.Unlock()

	gone := make(chan struct{})
	go func() {
		defer in.Close()
		for {
			select {
			case <-gone:
				return
			case l := <-out:
				if _, err := in.Write(l); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		s := bufio.NewScanner(back)
		for s.Scan() {
			if s.Text() == stopCommand {
				c.stop()
			}
		}
		close(gone)
		cmd.Wait()
		c.mu.Lock()
		if c.cmd == cmd {
			c.out, c.cmd = nil, nil
		}
		c.mu.Unlock()
	}()
	return nil
}

func (c *console) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cmd != nil {
		c.cmd.Process.Kill()
		c.out, c.cmd = nil, nil
	}
}

// runViewer is the console window's process.
func runViewer() {
	stop := func() { io.WriteString(os.Stdout, stopCommand+"\n") }
	if !win.OpenConsole("CrossShare", stop) {
		return
	}
	screen, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return
	}
	io.WriteString(screen, "Ctrl+C zaustavlja CrossShare. Ako samo zatvoriš ovaj prozor, program nastavlja da radi.\n\n")
	io.Copy(screen, os.Stdin) // ends when the program stops
}

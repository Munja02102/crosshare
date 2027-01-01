package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	osuser "os/user"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"crosshare/internal/win"
)

// Starting together with Windows. An ordinary program puts itself in the Run key
// of the person who uses it, which needs no administrator. That key cannot start
// a program as administrator, so a copy that runs as one makes a scheduled task
// instead. Windows keeps the setting: nothing about it is in config.json.

const (
	runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// Here Task Manager notes what the person has switched off in its own list.
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

type autostart struct {
	task      string // name in Task Scheduler and in the Run key
	exe, args string
}

func newAutostart(config string) (*autostart, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if config, err = filepath.Abs(config); err != nil {
		return nil, err
	}
	return &autostart{task: "CrosShare", exe: exe, args: `-config "` + config + `"`}, nil
}

func escapeXML(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// definition describes the task. The limits that are switched off would
// otherwise stop the program on battery power or after three days.
func (a *autostart) definition(sid string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Pokreće CrosShare kad se prijaviš u Windows. Isključuje se u podešavanjima programa.</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>%[1]s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
  </Settings>
  <Actions Context="Author"><Exec><Command>%s</Command><Arguments>%s</Arguments></Exec></Actions>
</Task>`, escapeXML(sid), escapeXML(a.exe), escapeXML(a.args))
}

func (a *autostart) command() string { return `"` + a.exe + `" ` + a.args }

// enabled reports whether Windows starts this copy of the program.
func (a *autostart) enabled() bool { return a.inRun() || a.inTask() }

func (a *autostart) inRun() bool {
	if !strings.EqualFold(win.UserText(runKey, a.task), a.command()) {
		return false
	}
	off := win.UserValue(approvedKey, a.task) // an odd first byte means no
	return len(off) == 0 || off[0]&1 == 0
}

func (a *autostart) taskFile() string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "Tasks", a.task)
}

func (a *autostart) inTask() bool {
	b, err := os.ReadFile(a.taskFile())
	if err != nil {
		return false
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	var t struct {
		Command   string `xml:"Actions>Exec>Command"`
		Arguments string `xml:"Actions>Exec>Arguments"`
	}
	// The text is already decoded, so its own claim to be UTF-16 must go.
	_, body, _ := strings.Cut(string(utf16.Decode(u)), "?>")
	return xml.Unmarshal([]byte(body), &t) == nil && strings.EqualFold(t.Command, a.exe) && strings.EqualFold(t.Arguments, a.args)
}

func (a *autostart) set(on bool) error {
	_, err := os.Stat(a.taskFile())
	task := !errors.Is(err, os.ErrNotExist)
	if !on {
		if err := win.DeleteUserValue(runKey, a.task); err != nil {
			return err
		}
		if !task {
			return nil
		}
		if !win.Elevated() {
			return errors.New("uključeno je dok je CrosShare radio kao administrator, pa ga još jednom tako pokreni i isključi")
		}
		return schtasks("/delete", "/tn", a.task, "/f")
	}
	if !win.Elevated() {
		if a.inTask() {
			return nil
		}
		if task { // both would start, and the second one would complain
			return errors.New("Windows već pali CrosShare iz drugog foldera, kao administrator. Prvo ga tamo isključi")
		}
		if err := win.SetUserText(runKey, a.task, a.command()); err != nil {
			return fmt.Errorf("Windows nije prihvatio izmenu: %w", err)
		}
		return win.DeleteUserValue(approvedKey, a.task)
	}
	me, err := osuser.Current()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "CrosShare-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	b := []byte{0xFF, 0xFE}
	for _, c := range utf16.Encode([]rune(a.definition(me.Uid))) {
		b = append(b, byte(c), byte(c>>8))
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err != nil || cerr != nil {
		return errors.Join(err, cerr)
	}
	if err := schtasks("/create", "/tn", a.task, "/xml", f.Name(), "/f"); err != nil {
		return err
	}
	return win.DeleteUserValue(runKey, a.task) // the task does it now
}

func schtasks(args ...string) error {
	c := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "schtasks.exe"), args...)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // no console
	if out, err := c.CombinedOutput(); err != nil {
		log.Printf("schtasks: %v: %s", err, bytes.TrimSpace(out))
		return errors.New("Windows nije prihvatio izmenu (Task Scheduler)")
	}
	return nil
}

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

// Starting together with Windows. The usual places for that, such as the Run
// key, cannot start a program as administrator, so a scheduled task does it.
// The task itself is the setting: nothing about it is kept in config.json.

type autostart struct {
	task      string // name in Task Scheduler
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

// enabled reports whether the task exists and starts this copy of the program.
func (a *autostart) enabled() bool {
	b, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "Tasks", a.task))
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
	if !win.Elevated() {
		return errors.New("pokreni CrosShare kao administrator da bi ovo promenio")
	}
	if !on {
		if _, err := os.Stat(filepath.Join(os.Getenv("SystemRoot"), "System32", "Tasks", a.task)); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return schtasks("/delete", "/tn", a.task, "/f")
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
	return schtasks("/create", "/tn", a.task, "/xml", f.Name(), "/f")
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

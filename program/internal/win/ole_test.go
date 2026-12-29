package win

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// These tests hand files to real Windows code without touching the mouse.

func onOleThread(t *testing.T) {
	runtime.LockOSThread() // for good: OLE stays with the thread
	if !OleInit() {
		t.Fatal("OLE did not start")
	}
	t.Cleanup(OleDone)
}

func waitCopied(d *DragData, path string, want []byte) bool {
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		Pump()
		if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, want) && !d.Copying() {
			return true
		}
	}
	return false
}

func TestExplorerTakesFiles(t *testing.T) {
	onOleThread(t)
	src, dst := filepath.Join(t.TempDir(), "šljiva.txt"), t.TempDir()
	os.WriteFile(src, []byte("sadržaj"), 0o600)
	d := &DragData{Files: []string{src}}
	if !DropInto(d, dst) {
		t.Fatal("the folder refused the file")
	}
	if !waitCopied(d, filepath.Join(dst, "šljiva.txt"), []byte("sadržaj")) {
		t.Fatal("the file was not copied")
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("the original is gone")
	}
}

func TestExplorerReadsFilesThatAreNotHere(t *testing.T) {
	onOleThread(t)
	dst := t.TempDir()
	big := bytes.Repeat([]byte("CrosShare "), 300_000)
	mod := time.Date(2020, 5, 6, 7, 8, 10, 0, time.UTC)
	d := &DragData{Items: []DragItem{
		{Path: "Čarobni folder", Dir: true, Mod: mod},
		{Path: `Čarobni folder\veliki.bin`, Size: int64(len(big)), Mod: mod, Open: func() io.ReadSeeker { return bytes.NewReader(big) }},
		{Path: "prazan.txt", Mod: mod, Open: func() io.ReadSeeker { return bytes.NewReader(nil) }},
	}}
	if !DropInto(d, dst) {
		t.Fatal("the folder refused the files")
	}
	p := filepath.Join(dst, "Čarobni folder", "veliki.bin")
	if !waitCopied(d, p, big) || !waitCopied(d, filepath.Join(dst, "prazan.txt"), nil) {
		t.Fatal("the files were not copied")
	}
	if i, _ := os.Stat(p); !i.ModTime().Equal(mod) {
		t.Errorf("the time became %v", i.ModTime())
	}
}

func TestTargetGetsPaths(t *testing.T) {
	onOleThread(t)
	want := []string{`C:\a b\č.txt`, `D:\x`}
	var got []string
	accept, left := true, 0
	target := &DropTarget{Enter: func(p []string) bool { got = p; return accept }, Leave: func() { left++ }, Drop: func() bool { return true }}
	h := Create(0, "STATIC", "", 0, 0, 0, 1, 1, 0)
	if !target.Register(h) {
		t.Fatal("not registered")
	}
	defer target.Revoke(h)
	if !target.Offer(&DragData{Files: want}) || !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	accept = false
	if target.Offer(&DragData{Files: want}) || left != 1 {
		t.Error("refused files were taken")
	}
	if target.Offer(&DragData{Items: []DragItem{{Path: "x"}}}) {
		t.Error("something that is not a file was taken")
	}
}

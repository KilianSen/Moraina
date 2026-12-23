package logfile

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenRotates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	f, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(bytes.Repeat([]byte("x"), maxSize)); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	f, err = open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("fresh\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if b, err := os.ReadFile(filepath.Join(dir, Name)); err != nil || string(b) != "fresh\n" {
		t.Errorf("log after rotating: %q %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, Name+".1")); err != nil || fi.Size() != maxSize {
		t.Errorf("the old log was not kept: %v", err)
	}
}

// Tests have a stderr: Start leaves the logger alone.
func TestStartKeepsStderr(t *testing.T) {
	dir := t.TempDir()
	Start(dir)
	if _, err := os.Stat(filepath.Join(dir, Name)); err == nil {
		t.Error("logged to a file although stderr is usable")
	}
}

package main

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A lock mutex nobody's window answers for (another program created it)
// counts as squatted; no mutex does not.
func TestLockSquatted(t *testing.T) {
	id := fmt.Sprintf("com.kiliansen.moraina.test%d", time.Now().UnixNano())
	if lockSquatted(id) {
		t.Fatal("a free lock counts as squatted")
	}
	name, _ := windows.UTF16PtrFromString("wails-app-" + id + "-sim")
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if !lockSquatted(id) {
		t.Error("a mutex without Moraina' window does not count as squatted")
	}
}

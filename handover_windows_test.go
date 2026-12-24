package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"moraina/internal/elevate"
	"moraina/internal/handover"
	"moraina/internal/snapshot"

	"golang.org/x/sys/windows"
)

// A normal launch hands its command line to the listener on this user's
// pipe (here this test process itself, unelevated, with an access list
// for this user: the elevated one's differs only in its owner).
func TestHandOverToElevated(t *testing.T) {
	if elevate.IsElevated() {
		// An elevated launch never hands over (CI runners run elevated).
		if handOverToElevated() {
			t.Error("an elevated process handed over")
		}
		t.Skip("elevated: only a normal launch hands over")
	}
	sid := elevate.CurrentUser()
	key, ok := snapshot.DeriveKey(handoverPurpose)
	if sid == "" || !ok {
		t.Skip("no user or key")
	}
	if handOverToElevated() {
		t.Fatal("handed over with nobody listening")
	}
	name := handoverPipe(sid)
	if !strings.Contains(name, instanceID(false)+".handover-") || strings.Contains(name, ".admin") {
		t.Errorf("pipe name %q", name)
	}
	got := make(chan handover.Request, 1)
	srv, err := handover.Listen(name, key, handover.SDDL(sid, sid), func(r handover.Request) { got <- r })
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if !handOverToElevated() {
		t.Fatal("not handed over")
	}
	select {
	case r := <-got:
		if len(r.Args) != len(os.Args) || r.Args[0] != os.Args[0] {
			t.Errorf("args %q, want %q", r.Args, os.Args)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing received")
	}

	// A normal instance comes first: with its lock taken, nothing is
	// handed to the elevated one.
	lock, _ := windows.UTF16PtrFromString("wails-app-" + instanceID(false) + "-sim")
	h, err := windows.CreateMutex(nil, false, lock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if handOverToElevated() {
		t.Error("handed over while a normal instance holds the lock")
	}
}

func TestNormalInstanceRunning(t *testing.T) {
	id := fmt.Sprintf("com.kiliansen.moraina.test%d", time.Now().UnixNano())
	if normalInstanceRunning(id) {
		t.Fatal("free lock counts as taken")
	}
	name, _ := windows.UTF16PtrFromString("wails-app-" + id + "-sim")
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if !normalInstanceRunning(id) {
		t.Error("taken lock counts as free")
	}
}

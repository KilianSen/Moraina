//go:build linux && !android

package sessionbus

import (
	"os"
	"testing"

	"github.com/godbus/dbus/v5"
)

// Run under dbus-run-session for a private bus; without a bus the test
// checks that the absence is reported, not fatal.
func TestSessionBus(t *testing.T) {
	ok, err := Available()
	if !ok {
		if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
			t.Fatalf("a bus address is set but no bus: %v", err)
		}
		if err == nil || TrayHost() {
			t.Fatal("no bus, yet no error or a tray host")
		}
		t.Skipf("no session bus: %v", err)
	}
	conn, _ := connect()
	const name = "com.kiliansen.diskvis.test.Watcher"
	if hasOwner(conn, name) {
		t.Fatal("an unowned name has an owner")
	}
	// Another connection claims a name, as a tray host does.
	other, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if reply, err := other.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("claiming %s: %v %v", name, reply, err)
	}
	if !hasOwner(conn, name) {
		t.Fatal("an owned name has no owner")
	}
	if os.Getenv("DISKVIS_EXPECT_TRAY") == "0" && TrayHost() {
		t.Fatal("a tray host on a bus without one")
	}
}

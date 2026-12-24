//go:build linux && !android

package sessionbus

import (
	"os"
	"testing"

	"github.com/godbus/dbus/v5"
)

// Run under dbus-run-session for a private bus; without a bus (or with a
// dead bus address) the test checks that the absence is reported, not
// fatal, and skips.
func TestSessionBus(t *testing.T) {
	ok, err := Available()
	if !ok {
		if err == nil || TrayHost() {
			t.Fatal("no bus, yet no error or a tray host")
		}
		// A stale address (an ssh or tmux session's, a container's) is
		// common; set DISKVIS_REQUIRE_SESSION_BUS=1 where a bus is set up.
		if os.Getenv("DISKVIS_REQUIRE_SESSION_BUS") == "1" {
			t.Fatalf("no session bus: %v", err)
		}
		t.Skipf("no session bus (DBUS_SESSION_BUS_ADDRESS=%q): %v", os.Getenv("DBUS_SESSION_BUS_ADDRESS"), err)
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

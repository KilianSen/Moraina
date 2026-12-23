//go:build unix && !darwin

package elevate

import (
	"strings"
	"testing"
)

func TestCommand(t *testing.T) {
	got := Command("/var/lib/my dir")
	if !strings.HasPrefix(got, "sudo ") || !strings.Contains(got, "'/var/lib/my dir'") {
		t.Errorf("Command = %s", got)
	}
	if Offered() != KindSudo || Relaunch(nil, 0) == nil {
		t.Error("Linux offers a command, not a relaunch")
	}
}

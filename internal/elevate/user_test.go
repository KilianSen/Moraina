package elevate

import (
	"errors"
	"testing"
)

func TestHandoff(t *testing.T) {
	args := append([]string{"--scan", `C:\x`}, HandoffArgs(`C:\Users\me\AppData\Roaming\Moraina`)...)
	user, dir := ParseHandoff(args)
	if user == "" || user != CurrentUser() || dir != `C:\Users\me\AppData\Roaming\Moraina` {
		t.Errorf("ParseHandoff(%q) = %q, %q", args, user, dir)
	}
	t.Cleanup(func() { SetLaunchingUser("") })
	SetLaunchingUser(CurrentUser())
	if ForeignUser() || CheckTrash() != nil {
		t.Error("the same user counts as foreign")
	}
	SetLaunchingUser("S-1-5-21-1-2-3-1001")
	if !ForeignUser() || !errors.Is(CheckTrash(), ErrForeignUser) {
		t.Error("another user is not foreign")
	}
	SetLaunchingUser("")
	if ForeignUser() {
		t.Error("an unknown launching user counts as foreign")
	}
}

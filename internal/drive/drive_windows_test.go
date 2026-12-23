package drive

import (
	"os"
	"testing"
)

func TestOfSystemDrive(t *testing.T) {
	root := os.Getenv("SystemDrive") + `\`
	info, err := Of(root)
	if err != nil {
		t.Fatalf("Of(%s): %v", root, err)
	}
	t.Logf("%s: %+v trim supported %v enabled %v", root, info, deref(info.TrimSupported), deref(info.TrimEnabled))
	if info.Device == "" {
		t.Error("no device")
	}
}

func TestCString(t *testing.T) {
	b := []byte("\x00\x00\x00\x00Samsung \x00SSD 990\x00")
	if s := cString(b, 4); s != "Samsung" {
		t.Errorf("got %q", s)
	}
	if s := cString(b, 0); s != "" {
		t.Errorf("offset 0: %q", s)
	}
	if s := cString(b, 99); s != "" {
		t.Errorf("out of range: %q", s)
	}
}

func deref(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

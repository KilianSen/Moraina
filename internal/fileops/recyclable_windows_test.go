package fileops

import (
	"errors"
	"strings"
	"testing"
)

func TestRecyclable(t *testing.T) {
	refused := []string{
		`C:\tmp\victim.`,
		`C:\tmp\trailing \file.txt`,
		`C:\` + strings.Repeat("a", 300),
		`\\server\share\file.txt`,
	}
	for _, p := range refused {
		if err := recyclable(p); !errors.Is(err, errNotRecyclable) {
			t.Errorf("recyclable(%q) = %v, want errNotRecyclable", p, err)
		}
	}
	for _, p := range []string{`C:\Users\someone\file.txt`, `C:\a\.hidden\b.txt`, `C:\a\..\b`} {
		if err := recyclable(p); err != nil {
			t.Errorf("recyclable(%q) = %v, want nil", p, err)
		}
	}
}

package main

import (
	"strings"
	"testing"
)

// fakeExpand expands the variables the tests use, like
// ExpandEnvironmentStrings (unknown ones stay as written).
func fakeExpand(s string) string {
	return strings.NewReplacer(
		"%LOCALAPPDATA%", `C:\Users\u\AppData\Local`,
		"%ProgramFiles%", `C:\Program Files`,
	).Replace(s)
}

const dir = `C:\Users\u\AppData\Local\Programs\Moraina\bin`

func TestAddDir(t *testing.T) {
	cases := []struct {
		name, list, want string
		changed          bool
	}{
		{"empty", "", dir, true},
		{"appends", `C:\Windows;C:\Tools`, `C:\Windows;C:\Tools;` + dir, true},
		{"drops empty entries", `;C:\Windows;; ;C:\Tools;`, `C:\Windows;C:\Tools;` + dir, true},
		{"keeps variables as written", `%SystemRoot%\system32;C:\Tools`, `%SystemRoot%\system32;C:\Tools;` + dir, true},
		{"there", `C:\Windows;` + dir, "", false},
		{"there, other case", `C:\Windows;` + strings.ToUpper(dir), "", false},
		{"there, trailing backslash", dir + `\`, "", false},
		{"there, quoted", `"` + dir + `"`, "", false},
		{"there, quoted with spaces", ` "` + dir + `\" `, "", false},
		{"there, with a variable", `%LOCALAPPDATA%\Programs\Moraina\bin;C:\Tools`, "", false},
		{"unknown variable", `%NOPE%\Moraina\bin`, `%NOPE%\Moraina\bin;` + dir, true},
		{"parent is not it", `C:\Users\u\AppData\Local\Programs\Moraina`, `C:\Users\u\AppData\Local\Programs\Moraina;` + dir, true},
		{"longer is not it", dir + `2`, dir + `2;` + dir, true},
	}
	for _, c := range cases {
		got, changed := addDir(c.list, dir, fakeExpand)
		if changed != c.changed {
			t.Errorf("%s: changed %v, want %v", c.name, changed, c.changed)
			continue
		}
		if !changed {
			if got != c.list {
				t.Errorf("%s: unchanged list became %q", c.name, got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAddDirCleansDir(t *testing.T) {
	got, changed := addDir(`C:\Windows`, ` "`+dir+`\" `, nil)
	if !changed || got != `C:\Windows;`+dir {
		t.Fatalf("got %q %v", got, changed)
	}
}

func TestRemoveDir(t *testing.T) {
	cases := []struct {
		name, list, want string
		changed          bool
	}{
		{"empty", "", "", false},
		{"absent", `C:\Windows;;C:\Tools`, "", false},
		{"only", dir, "", true},
		{"middle", `C:\Windows;` + dir + `;C:\Tools`, `C:\Windows;C:\Tools`, true},
		{"every copy", dir + `;C:\Windows;` + dir + `\;"` + dir + `"`, `C:\Windows`, true},
		{"other case", strings.ToLower(dir) + `;C:\Tools`, `C:\Tools`, true},
		{"with a variable", `%LOCALAPPDATA%\Programs\Moraina\bin;C:\Tools`, `C:\Tools`, true},
		{"drops empty entries", `;C:\Windows;;` + dir + `; ;%SystemRoot%`, `C:\Windows;%SystemRoot%`, true},
		{"parent stays", `C:\Users\u\AppData\Local\Programs\Moraina;` + dir, `C:\Users\u\AppData\Local\Programs\Moraina`, true},
	}
	for _, c := range cases {
		got, changed := removeDir(c.list, dir, fakeExpand)
		if changed != c.changed {
			t.Errorf("%s: changed %v, want %v", c.name, changed, c.changed)
			continue
		}
		want := c.want
		if !changed {
			want = c.list
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", c.name, got, want)
		}
	}
}

func TestNamesWithoutExpand(t *testing.T) {
	if names(`%LOCALAPPDATA%\Programs\Moraina\bin`, dir, nil) {
		t.Error("a variable matched without expanding")
	}
	if names("", "", nil) || names(`  ""  `, "", fakeExpand) {
		t.Error("an empty entry named something")
	}
}

func TestAddThenRemoveRoundTrip(t *testing.T) {
	list := `%SystemRoot%\system32;C:\Tools`
	added, ok := addDir(list, dir, fakeExpand)
	if !ok {
		t.Fatal("not added")
	}
	if _, again := addDir(added, dir, fakeExpand); again {
		t.Fatal("added twice")
	}
	removed, ok := removeDir(added, dir, fakeExpand)
	if !ok || removed != list {
		t.Fatalf("got %q %v, want %q", removed, ok, list)
	}
}

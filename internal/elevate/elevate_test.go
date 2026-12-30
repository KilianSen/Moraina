package elevate

import "testing"

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/home/me":       "/home/me",
		"":               "''",
		"/home/my files": "'/home/my files'",
		"/it's":          `'/it'\''s'`,
		"/a$(rm -rf ~)":  "'/a$(rm -rf ~)'",
		"/semi;colon":    "'/semi;colon'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestSudoCommand(t *testing.T) {
	if got, want := sudoCommand("/var/lib", "/usr/local/bin/moraina-cli"),
		"sudo /usr/local/bin/moraina-cli scan --depth 2 /var/lib"; got != want {
		t.Errorf("with cli: %s, want %s", got, want)
	}
	if got, want := sudoCommand("/my dir", ""),
		"sudo du -x -h -d 2 -- '/my dir' | sort -h | tail -n 40"; got != want {
		t.Errorf("without cli: %s, want %s", got, want)
	}
}

func TestIsProtected(t *testing.T) {
	const home = "/Users/me"
	for path, want := range map[string]bool{
		"/Users/me/Library/Mail":                                   true,
		"/Users/me/Library/Mail/V10/x":                             true,
		"/Users/me/Library/Mailbox":                                false,
		"/Users/me/Library/Containers/com.apple.Safari/Data":       true,
		"/Users/me/Library/Containers/com.example.app":             false,
		"/Users/me/Library/Group Containers/group.com.apple.notes": true,
		"/Library/Application Support/com.apple.TCC":               true,
		"/Users/me/Documents/x":                                    true,
		"/Users/me/Projects":                                       false,
		"/Users/other/Library/Mail":                                false,
		"/Volumes/USB":                                             true,
	} {
		if got := isProtected(path, home); got != want {
			t.Errorf("isProtected(%q) = %v, want %v", path, got, want)
		}
	}
	if isProtected("/Users/me/Library/Mail", "") {
		t.Error("home-relative folders matched without a home")
	}
}

func TestReachesProtected(t *testing.T) {
	const home = "/Users/me"
	for root, want := range map[string]bool{
		"/":                       true,
		"/Users":                  true,
		"/Users/me":               true,
		"/Users/me/Library":       true,
		"/Users/me/Documents/x":   true,
		"/Library":                true, // Application Support/com.apple.TCC
		"/Users/me/Projects":      false,
		"/Users/other":            false,
		"/opt/homebrew":           false,
		"/Users/me/Library/Fonts": false,
	} {
		if got := reachesProtected(root, home); got != want {
			t.Errorf("reachesProtected(%q) = %v, want %v", root, got, want)
		}
	}
}

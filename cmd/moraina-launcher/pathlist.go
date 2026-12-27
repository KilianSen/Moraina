package main

import "strings"

// The PATH list edits behind --moraina-path, kept free of the registry so
// that they can be tested on every system.

// cleanEntry is a PATH entry or folder as compared: without surrounding
// spaces and quotes, and without a trailing backslash or slash.
func cleanEntry(p string) string {
	return strings.TrimRight(strings.Trim(strings.TrimSpace(p), `"`), `\/`)
}

// names reports whether the PATH entry names dir (cleaned), written as it
// is or with variables (%LOCALAPPDATA%\Programs\Moraina), ignoring case.
// expand expands %VARIABLES%; nil compares the entry as written only.
func names(entry, dir string, expand func(string) string) bool {
	e := cleanEntry(entry)
	if e == "" {
		return false
	}
	if strings.EqualFold(e, dir) {
		return true
	}
	return expand != nil && strings.Contains(e, "%") && strings.EqualFold(cleanEntry(expand(e)), dir)
}

// addDir returns list with dir appended (empty entries dropped, the others
// kept as written), or list and false if an entry names dir already.
func addDir(list, dir string, expand func(string) string) (string, bool) {
	dir = cleanEntry(dir)
	kept := make([]string, 0, strings.Count(list, ";")+2)
	for e := range strings.SplitSeq(list, ";") {
		if names(e, dir, expand) {
			return list, false
		}
		if strings.TrimSpace(e) != "" {
			kept = append(kept, e)
		}
	}
	return strings.Join(append(kept, dir), ";"), true
}

// removeDir returns list without the entries naming dir (empty entries
// dropped, the others kept as written), or list and false if none names
// it.
func removeDir(list, dir string, expand func(string) string) (string, bool) {
	dir = cleanEntry(dir)
	kept := make([]string, 0, strings.Count(list, ";")+1)
	found := false
	for e := range strings.SplitSeq(list, ";") {
		switch {
		case names(e, dir, expand):
			found = true
		case strings.TrimSpace(e) != "":
			kept = append(kept, e)
		}
	}
	if !found {
		return list, false
	}
	return strings.Join(kept, ";"), true
}

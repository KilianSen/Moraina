package scan

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"diskvis/internal/patterns"
)

// The search box's query syntax. A query is a list of terms separated by
// spaces; an item matches if it matches all of them. A term is negated with
// a leading "-". Values with spaces are quoted: path:"Program Files".
//
//	report             name contains "report" (case-insensitive)
//	*.iso  IMG_????.*  name matches the glob (* ? [a-z] [!0-9])
//	re:^img_\d+        name matches the regular expression (case-insensitive)
//	is:file is:folder  kind; also is:tagged, is:empty, is:link, is:error, is:cloud,
//	                   is:hidden (also searches hidden items while the views
//	                   hide them), is:excluded
//	type:video         a group of extensions: video, image, audio, archive,
//	                   disk-image, document, code, installer (also file, substring)
//	ext:iso,img        extension, one of a comma-separated list
//	size>1GB           size in the current mode; >, >=, <, <=, =, size:1GB..4GB.
//	                   Units are always binary (1 GB = 1 GiB = 1024³ bytes),
//	                   whatever units the app shows sizes in
//	modified<2025-01-01 / modified>2025-06 / modified:2025
//	                   modification time before, after or within a date
//	age>1y  age<30d    older or newer than (d, w, mo, y; also h)
//	rule:node-modules  matched by a cleanup rule (rule:any, rule:none)
//	safety:safe        matched by a rule of that safety level
//	path:src/lib       the path below the scanned folder contains the text
//	in:Downloads       inside a folder of that name (or glob)

// QueryTerm describes one parsed term, for the chips under the search box.
// Start and End are offsets in UTF-16 code units, as JavaScript counts them.
type QueryTerm struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Raw     string `json:"raw"`
	Negated bool   `json:"negated"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
}

// QueryError is a term that could not be parsed.
type QueryError struct {
	Msg   string `json:"msg"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

func (e *QueryError) Error() string { return e.Msg }

// Kind restricts a query to files or folders.
type Kind int

const (
	kindAny Kind = iota
	kindFile
	kindDir
)

// Query is a parsed search query.
type Query struct {
	Terms []QueryTerm
	preds []pred
	// anc are the terms that depend on a node's ancestors (in:, path:).
	anc []ancTerm
	// kind is set when every match must be a file (or a substring), so that
	// the walk can skip the other kind cheaply.
	kind Kind
	// wantsHidden: the query asks for hidden items (is:hidden), so they
	// are searched even while the tree hides them.
	wantsHidden bool
}

// pred tests one node. size is the node's size in the query's mode.
type pred struct {
	test    func(n *Node, size int64) bool
	negated bool
}

// ancTerm is a term on a node's position in the tree. It is evaluated once
// per directory and inherited by everything below it.
type ancTerm struct {
	// self: the term also looks at the node itself (path:), not only at its
	// ancestors (in:).
	self    bool
	negated bool
	// name tests the name of a folder above the node (in:), path the path
	// of the node below the scanned folder (path:).
	name func(s string) bool
	path func(p []byte) bool
}

// typeGroups are the extension groups of type:.
var typeGroups = map[string][]string{
	"video":      {"mp4", "mkv", "avi", "mov", "wmv", "flv", "webm", "m4v", "mpg", "mpeg", "m2ts", "mts", "3gp", "vob", "ogv"},
	"image":      {"jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff", "webp", "heic", "heif", "avif", "raw", "cr2", "cr3", "nef", "arw", "dng", "orf", "rw2", "svg", "ico", "psd", "xcf"},
	"audio":      {"mp3", "flac", "wav", "aac", "ogg", "oga", "m4a", "wma", "opus", "aiff", "aif", "alac", "mid", "midi", "ape"},
	"archive":    {"zip", "rar", "7z", "tar", "gz", "tgz", "bz2", "tbz2", "xz", "txz", "zst", "lz4", "lzma", "cab", "z"},
	"disk-image": {"iso", "img", "vhd", "vhdx", "vmdk", "qcow2", "vdi", "dmg", "wim", "esd", "hdd"},
	"document":   {"pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "odt", "ods", "odp", "rtf", "txt", "md", "epub", "csv", "pages", "numbers", "key"},
	"code":       {"go", "js", "mjs", "cjs", "ts", "tsx", "jsx", "py", "rs", "c", "h", "cc", "cpp", "hpp", "cs", "java", "kt", "swift", "rb", "php", "sh", "ps1", "bat", "html", "css", "scss", "json", "yaml", "yml", "toml", "xml", "sql", "lua", "vue", "svelte"},
	"installer":  {"exe", "msi", "msix", "msixbundle", "appx", "appxbundle", "pkg", "deb", "rpm", "apk", "appimage", "snap", "flatpak"},
}

// typeAliases maps the spellings type: accepts to a group.
var typeAliases = map[string]string{
	"video": "video", "videos": "video", "movie": "video", "movies": "video",
	"image": "image", "images": "image", "picture": "image", "pictures": "image", "photo": "image", "photos": "image",
	"audio": "audio", "music": "audio", "sound": "audio",
	"archive": "archive", "archives": "archive", "compressed": "archive",
	"disk-image": "disk-image", "diskimage": "disk-image", "disk": "disk-image", "iso": "disk-image", "vm": "disk-image",
	"document": "document", "documents": "document", "doc": "document", "docs": "document",
	"code": "code", "source": "code",
	"installer": "installer", "installers": "installer", "executable": "installer", "exe": "installer",
}

// TypeGroups lists the extension groups of type:, for the UI.
func TypeGroups() map[string][]string { return typeGroups }

// keyAliases maps the keys the syntax accepts to the canonical ones.
var keyAliases = map[string]string{
	"name": "name", "re": "re", "regex": "re", "is": "is", "kind": "is",
	"type": "type", "ext": "ext", "size": "size",
	"modified": "modified", "mtime": "modified", "date": "modified",
	"before": "before", "after": "after", "age": "age", "older": "older", "newer": "newer",
	"rule": "rule", "tag": "rule", "safety": "safety", "path": "path", "in": "in", "under": "in",
}

// token is one space-separated term, with its offsets in bytes.
type token struct {
	text       string // unquoted
	start, end int
}

// tokenize splits q at spaces outside double quotes and removes the quotes.
func tokenize(q string) []token {
	var out []token
	i := 0
	for i < len(q) {
		r, w := utf8.DecodeRuneInString(q[i:])
		if unicode.IsSpace(r) {
			i += w
			continue
		}
		start := i
		var b strings.Builder
		quoted := false
		for i < len(q) {
			r, w := utf8.DecodeRuneInString(q[i:])
			if r == '"' {
				quoted = !quoted
				i += w
				continue
			}
			if !quoted && unicode.IsSpace(r) {
				break
			}
			b.WriteString(q[i : i+w])
			i += w
		}
		out = append(out, token{b.String(), start, i})
	}
	return out
}

// utf16Len is the length of s in UTF-16 code units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// queryEnv is what parsing depends on besides the text.
type queryEnv struct {
	now   time.Time
	rules []patterns.Rule
}

// ParseQuery parses a search query. now anchors relative times (age>1y),
// rules are the cleanup rules rule: and safety: refer to.
func ParseQuery(q string, now time.Time, rules []patterns.Rule) (*Query, error) {
	env := queryEnv{now: now, rules: rules}
	out := &Query{}
	kinds := map[Kind]bool{}
	for _, tok := range tokenize(q) {
		start := utf16Len(q[:tok.start])
		term := QueryTerm{Raw: q[tok.start:tok.end], Start: start, End: start + utf16Len(q[tok.start:tok.end])}
		text := tok.text
		if len(text) > 1 && text[0] == '-' {
			term.Negated = true
			text = text[1:]
		}
		fail := func(format string, args ...any) error {
			return &QueryError{Msg: fmt.Sprintf(format, args...), Start: term.Start, End: term.End}
		}
		key, op, value := splitTerm(text)
		if key == "" {
			key, op, value = "name", ":", text
		}
		var err error
		switch key {
		case "name":
			err = out.addName(&term, value, false)
		case "re":
			err = out.addName(&term, value, true)
		case "is", "type":
			var k Kind
			k, err = out.addType(&term, key, value)
			if err == nil && k != kindAny && !term.Negated {
				kinds[k] = true
			}
		case "ext":
			err = out.addExt(&term, value)
		case "size":
			err = out.addSize(&term, op, value)
		case "modified", "before", "after", "age", "older", "newer":
			err = out.addTime(&term, key, op, value, env)
		case "rule":
			err = out.addRule(&term, value, env)
		case "safety":
			err = out.addSafety(&term, value, env)
		case "path":
			err = out.addPath(&term, value)
		case "in":
			err = out.addIn(&term, value)
		}
		if err != nil {
			return nil, fail("%s", err.Error())
		}
		if term.Negated {
			term.Label = "not " + term.Label
		}
		out.Terms = append(out.Terms, term)
	}
	switch {
	case kinds[kindFile] && kinds[kindDir]:
		out.kind = kindAny // nothing can match; the predicates say so
	case kinds[kindFile]:
		out.kind = kindFile
	case kinds[kindDir]:
		out.kind = kindDir
	}
	return out, nil
}

// splitTerm splits "size>=1GB" into ("size", ">=", "1GB"). key is "" if
// text does not start with a known key and an operator.
func splitTerm(text string) (key, op, value string) {
	i := strings.IndexAny(text, ":<>=")
	if i <= 0 {
		return "", "", ""
	}
	canon, ok := keyAliases[strings.ToLower(text[:i])]
	if !ok {
		return "", "", ""
	}
	rest := text[i:]
	for _, o := range []string{">=", "<=", ":", ">", "<", "="} {
		if strings.HasPrefix(rest, o) {
			op, value = o, rest[len(o):]
			break
		}
	}
	// "size:>1GB" is "size>1GB".
	if op == ":" {
		for _, o := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(value, o) {
				op, value = o, value[len(o):]
				break
			}
		}
	}
	return canon, op, value
}

func (q *Query) add(term *QueryTerm, test func(*Node, int64) bool) {
	q.preds = append(q.preds, pred{test: test, negated: term.Negated})
}

// nameMatcher returns a function that matches names against value: a
// regular expression, a glob if value has wildcards, else a substring.
func nameMatcher(value string, re bool) (match func(string) bool, label string, err error) {
	if !re && strings.HasPrefix(value, "re:") {
		re, value = true, value[3:]
	}
	switch {
	case value == "":
		return nil, "", errors.New("empty name")
	case re:
		rx, err := regexp.Compile("(?i)" + value)
		if err != nil {
			msg := err.Error()
			if e, ok := errors.AsType[*syntax.Error](err); ok {
				msg = string(e.Code) + ": " + e.Expr
			}
			return nil, "", fmt.Errorf("invalid regular expression: %s", msg)
		}
		label := "Name matches /" + value + "/"
		// A literal every match must contain rules out most names faster
		// than the regular expression can.
		if lit := requiredLiteral(value); lit != "" {
			f := newSubstring(lit)
			return func(s string) bool { return f.in(s) && rx.MatchString(s) }, label, nil
		}
		return rx.MatchString, label, nil
	case strings.ContainsAny(value, "*?["):
		g, err := compileGlob(value)
		if err != nil {
			return nil, "", err
		}
		return g.match, "Name is " + value, nil
	default:
		f := newSubstring(value)
		return f.in, "Name contains “" + value + "”", nil
	}
}

// requiredLiteral returns the longest literal that every match of the
// regular expression contains (ignoring case), or "".
func requiredLiteral(expr string) string {
	re, err := syntax.Parse(expr, syntax.Perl|syntax.FoldCase)
	if err != nil {
		return ""
	}
	re = re.Simplify()
	parts := []*syntax.Regexp{re}
	if re.Op == syntax.OpConcat {
		parts = re.Sub
	}
	best := ""
	for _, p := range parts {
		if p.Op == syntax.OpCapture && len(p.Sub) == 1 {
			p = p.Sub[0]
		}
		if p.Op == syntax.OpLiteral && len(p.Rune) > len([]rune(best)) {
			best = string(p.Rune)
		}
	}
	return strings.ToLower(best)
}

func (q *Query) addName(term *QueryTerm, value string, re bool) error {
	match, label, err := nameMatcher(value, re)
	if err != nil {
		return err
	}
	term.Key, term.Label = "name", label
	q.add(term, func(n *Node, _ int64) bool { return match(n.Name) })
	return nil
}

func (q *Query) addType(term *QueryTerm, key, value string) (Kind, error) {
	v := strings.ToLower(value)
	term.Key = "type"
	switch v {
	case "file", "files":
		term.Key, term.Label = "kind", "Files"
		q.add(term, func(n *Node, _ int64) bool { return !n.IsDir() })
		return kindFile, nil
	case "folder", "folders", "dir", "dirs", "directory", "directories":
		term.Key, term.Label = "kind", "Folders"
		q.add(term, func(n *Node, _ int64) bool { return n.IsDir() })
		return kindDir, nil
	}
	if key == "is" {
		var f uint32
		switch v {
		case "tagged", "matched":
			term.Key, term.Label = "rule", "Any cleanup rule"
			q.add(term, func(n *Node, _ int64) bool { return n.tag() != 0 })
			return kindAny, nil
		case "empty":
			term.Label = "Empty"
			q.add(term, func(n *Node, _ int64) bool {
				if n.IsDir() {
					return len(n.children) == 0 && !n.has(flagErr|flagCloud|flagLink|flagMount)
				}
				return n.size.Load() == 0 && !n.has(flagLink)
			})
			return kindAny, nil
		case "link", "links":
			f, term.Label = flagLink, "Links"
		case "error", "unreadable", "denied":
			f, term.Label = flagErr, "Unreadable"
		case "cloud":
			f, term.Label = flagCloud, "Cloud only"
		case "hidden":
			f, term.Label = flagHidden, "Hidden"
			q.wantsHidden = q.wantsHidden || !term.Negated
		case "excluded":
			f, term.Label = flagExcluded, "Excluded"
		default:
			return kindAny, fmt.Errorf("unknown is:%s (try file, folder, tagged, empty, link, error, cloud, hidden)", value)
		}
		q.add(term, func(n *Node, _ int64) bool { return n.has(f) })
		return kindAny, nil
	}
	group, ok := typeAliases[v]
	if !ok {
		return kindAny, fmt.Errorf("unknown type:%s (try video, image, audio, archive, disk-image, document, code, installer)", value)
	}
	term.Label = "Type " + group
	set := extSet(typeGroups[group])
	q.add(term, func(n *Node, _ int64) bool { return !n.IsDir() && set.has(n.Name) })
	return kindFile, nil
}

// exts is a set of lowercase extensions without the dot.
type exts map[string]struct{}

func extSet(list []string) exts {
	s := make(exts, len(list))
	for _, e := range list {
		s[e] = struct{}{}
	}
	return s
}

// has reports whether name has one of the extensions. It does not
// allocate.
func (s exts) has(name string) bool {
	var buf [maxExtLen]byte
	ext := extOf(name, &buf)
	if ext == nil {
		return false
	}
	_, ok := s[string(ext[1:])]
	return ok
}

func (q *Query) addExt(term *QueryTerm, value string) error {
	var list []string
	for e := range strings.SplitSeq(strings.ToLower(value), ",") {
		if e = strings.TrimPrefix(strings.TrimSpace(e), "."); e != "" {
			list = append(list, e)
		}
	}
	if len(list) == 0 {
		return errors.New("ext: needs an extension, e.g. ext:iso")
	}
	term.Key, term.Label = "ext", "."+strings.Join(list, ", .")
	set := extSet(list)
	q.add(term, func(n *Node, _ int64) bool { return !n.IsDir() && set.has(n.Name) })
	return nil
}

// ParseSize parses "1.5GB", "200 MB", "10k" or "4096" (bytes). Units are
// always binary, whether written KB or KiB and whatever units the app
// shows sizes in (Settings > Display): 1 KB = 1 KiB = 1024 bytes. One rule
// keeps a saved query meaning the same thing everywhere.
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.' || s[i] == ',') {
		i++
	}
	num, unit := strings.ReplaceAll(s[:i], ",", "."), strings.TrimSpace(s[i:])
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("invalid size %q (try 500MB or 1.5GB)", s)
	}
	unit = strings.TrimSuffix(strings.TrimSuffix(unit, "ib"), "b")
	exp := 0
	if unit != "" {
		exp = strings.Index("kmgtp", unit) + 1
	}
	if unit != "" && (exp == 0 || len(unit) != 1) {
		return 0, fmt.Errorf("invalid size unit in %q (use B, KB, MB, GB or TB)", s)
	}
	for range exp {
		v *= 1024
	}
	// float64(MaxInt64) rounds up to 2^63, which no int64 holds: converting
	// it or more gives a negative number on most machines.
	if v >= math.MaxInt64 {
		return 0, fmt.Errorf("size %q is too large", s)
	}
	return int64(v), nil
}

// FormatSize formats a byte count for labels, in the binary units the
// query uses (KiB, GiB), so that a label says what a term means.
func FormatSize(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if v != float64(int64(v)) {
		s = strconv.FormatFloat(v, 'f', 1, 64)
	}
	return s + " " + units[i]
}

func (q *Query) addSize(term *QueryTerm, op, value string) error {
	term.Key = "size"
	if lo, hi, ok := strings.Cut(value, ".."); ok && op == ":" {
		a, err := ParseSize(lo)
		if err != nil {
			return err
		}
		b, err := ParseSize(hi)
		if err != nil {
			return err
		}
		term.Label = "Size " + FormatSize(a) + "–" + FormatSize(b)
		q.add(term, func(_ *Node, size int64) bool { return size >= a && size <= b })
		return nil
	}
	v, err := ParseSize(value)
	if err != nil {
		return err
	}
	if op == ":" {
		op = ">="
	}
	term.Label = "Size " + strings.NewReplacer(">=", "≥", "<=", "≤").Replace(op) + " " + FormatSize(v)
	q.add(term, compareInt(op, v, func(_ *Node, size int64) int64 { return size }))
	return nil
}

// compareInt returns a test of "get(n) op v".
func compareInt(op string, v int64, get func(*Node, int64) int64) func(*Node, int64) bool {
	switch op {
	case ">":
		return func(n *Node, s int64) bool { return get(n, s) > v }
	case ">=":
		return func(n *Node, s int64) bool { return get(n, s) >= v }
	case "<":
		return func(n *Node, s int64) bool { return get(n, s) < v }
	case "<=":
		return func(n *Node, s int64) bool { return get(n, s) <= v }
	default:
		return func(n *Node, s int64) bool { return get(n, s) == v }
	}
}

// parseDate parses 2025, 2025-03 or 2025-03-14 (local time) and returns
// the period it names: [from, to).
func parseDate(s string, loc *time.Location) (from, to time.Time, err error) {
	for _, f := range []struct {
		layout string
		next   func(time.Time) time.Time
	}{
		{"2006-01-02", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }},
		{"2006-1-2", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }},
		{"2006-01", func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }},
		{"2006", func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }},
	} {
		if t, err := time.ParseInLocation(f.layout, s, loc); err == nil {
			return t, f.next(t), nil
		}
	}
	return time.Time{}, time.Time{}, fmt.Errorf("invalid date %q (use 2025-01-31, 2025-01 or 2025)", s)
}

// parseAge parses "30d", "2w", "6mo", "1y" or "12h" and returns the time
// that long before now.
func parseAge(s string, now time.Time) (time.Time, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid age %q (try 30d, 6mo or 1y)", s)
	}
	switch strings.TrimSpace(s[i:]) {
	case "h", "hour", "hours":
		return now.Add(-time.Duration(n) * time.Hour), nil
	case "d", "day", "days":
		return now.AddDate(0, 0, -n), nil
	case "w", "week", "weeks":
		return now.AddDate(0, 0, -7*n), nil
	case "m", "mo", "month", "months":
		return now.AddDate(0, -n, 0), nil
	case "y", "year", "years":
		return now.AddDate(-n, 0, 0), nil
	}
	return time.Time{}, fmt.Errorf("invalid age unit in %q (use d, w, mo or y)", s)
}

func (q *Query) addTime(term *QueryTerm, key, op, value string, env queryEnv) error {
	term.Key = "modified"
	mtime := func(n *Node, _ int64) int64 { return n.MTime() }
	// An unknown time (0) matches no time filter, nor its negation.
	add := func(test func(*Node, int64) bool) {
		neg := term.Negated
		q.preds = append(q.preds, pred{test: func(n *Node, s int64) bool { return n.MTime() > 0 && test(n, s) != neg }})
	}
	switch key {
	case "age", "older", "newer":
		at, err := parseAge(value, env.now)
		if err != nil {
			return err
		}
		older := key == "older" || (key == "age" && (op == ">" || op == ">=" || op == ":"))
		if key == "age" && op == "=" {
			return fmt.Errorf("use age>%s or age<%s", value, value)
		}
		if older {
			term.Label = "Older than " + value
			add(compareInt("<", at.Unix(), mtime))
		} else {
			term.Label = "Newer than " + value
			add(compareInt(">=", at.Unix(), mtime))
		}
		return nil
	case "before":
		op = "<"
	case "after":
		op = ">"
	}
	// A date, or an age meaning "that long ago".
	from, to, err := parseDate(value, env.now.Location())
	if err != nil {
		at, ageErr := parseAge(value, env.now)
		if ageErr != nil {
			return err
		}
		from, to = at, at
	}
	switch op {
	case "<":
		term.Label = "Modified before " + value
		add(compareInt("<", from.Unix(), mtime))
	case "<=":
		term.Label = "Modified until " + value
		add(compareInt("<", to.Unix(), mtime))
	case ">":
		term.Label = "Modified after " + value
		add(compareInt(">=", to.Unix(), mtime))
	case ">=":
		term.Label = "Modified since " + value
		add(compareInt(">=", from.Unix(), mtime))
	default:
		if from.Equal(to) {
			return fmt.Errorf("use modified<%s or modified>%s", value, value)
		}
		term.Label = "Modified in " + value
		a, b := from.Unix(), to.Unix()
		add(func(n *Node, _ int64) bool { return n.MTime() >= a && n.MTime() < b })
	}
	return nil
}

func (q *Query) addRule(term *QueryTerm, value string, env queryEnv) error {
	v := strings.ToLower(value)
	term.Key = "rule"
	switch v {
	case "any", "*", "":
		term.Label = "Any cleanup rule"
		q.add(term, func(n *Node, _ int64) bool { return n.tag() != 0 })
		return nil
	case "none":
		term.Label = "No cleanup rule"
		q.add(term, func(n *Node, _ int64) bool { return n.tag() == 0 })
		return nil
	}
	var tags []patterns.Tag
	var names []string
	for _, r := range env.rules {
		if strings.EqualFold(r.ID, v) {
			tags, names = []patterns.Tag{r.Tag}, []string{r.Name}
			break
		}
		if strings.Contains(strings.ToLower(r.ID), v) || strings.Contains(strings.ToLower(r.Name), v) {
			tags = append(tags, r.Tag)
			names = append(names, r.Name)
		}
	}
	if len(tags) == 0 {
		return fmt.Errorf("no cleanup rule matches %q", value)
	}
	term.Label = "Rule " + strings.Join(names, ", ")
	if len(names) > 2 {
		term.Label = fmt.Sprintf("Rule %s and %d more", names[0], len(names)-1)
	}
	var set [1 << 16]bool
	for _, t := range tags {
		set[t] = true
	}
	q.add(term, func(n *Node, _ int64) bool { return set[n.tag()] })
	return nil
}

func (q *Query) addSafety(term *QueryTerm, value string, env queryEnv) error {
	want := patterns.Safety(strings.ToLower(value))
	if want != patterns.Safe && want != patterns.Rebuildable && want != patterns.Review {
		return fmt.Errorf("unknown safety:%s (use safe, rebuildable or review)", value)
	}
	set := map[patterns.Tag]bool{}
	for _, r := range env.rules {
		if r.Safety == want {
			set[r.Tag] = true
		}
	}
	term.Key, term.Label = "safety", "Safety "+string(want)
	q.add(term, func(n *Node, _ int64) bool { return set[n.tag()] })
	return nil
}

func (q *Query) addPath(term *QueryTerm, value string) error {
	if value == "" {
		return errors.New("path: needs some text, e.g. path:src")
	}
	// Either slash works as the separator.
	norm := strings.ReplaceAll(strings.ReplaceAll(value, "\\", "/"), "/", string(filepath.Separator))
	f := newSubstring(norm)
	term.Key, term.Label = "path", "Path contains “"+value+"”"
	q.anc = append(q.anc, ancTerm{self: true, negated: term.Negated, path: func(p []byte) bool { return foldContains(p, f) }})
	return nil
}

func (q *Query) addIn(term *QueryTerm, value string) error {
	if value == "" {
		return errors.New("in: needs a folder name, e.g. in:Downloads")
	}
	var test func(string) bool
	if strings.ContainsAny(value, "*?[") {
		g, err := compileGlob(value)
		if err != nil {
			return err
		}
		test = g.match
	} else {
		test = func(s string) bool { return strings.EqualFold(s, value) }
	}
	term.Key, term.Label = "in", "In folder “"+value+"”"
	q.anc = append(q.anc, ancTerm{negated: term.Negated, name: test})
	return nil
}

// substring is a case-insensitive substring search that does not allocate
// for ASCII names.
type substring struct {
	needle string // lowercase
	ascii  bool
}

func newSubstring(s string) substring {
	return substring{needle: strings.ToLower(s), ascii: isASCII(s)}
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// in reports whether s contains the needle, ignoring case.
func (f substring) in(s string) bool { return foldContains(s, f) }

// foldContains reports whether s contains f's needle, ignoring case.
func foldContains[S string | []byte](s S, f substring) bool {
	n := f.needle
	if n == "" {
		return true
	}
	if !f.ascii {
		if isASCII(string(s)) {
			return false
		}
		return strings.Contains(strings.ToLower(string(s)), n)
	}
	c0 := n[0]
	c0u := c0
	if 'a' <= c0 && c0 <= 'z' {
		c0u = c0 - ('a' - 'A')
	}
	for i := 0; i+len(n) <= len(s); i++ {
		if c := s[i]; c != c0 && c != c0u {
			continue
		}
		j := 1
		for j < len(n) && lowerASCII(s[i+j]) == n[j] {
			j++
		}
		if j == len(n) {
			return true
		}
	}
	return false
}

// glob is a case-insensitive wildcard pattern over a whole name: * matches
// any run of characters, ? one character, [abc], [a-z] and [!0-9] one of a
// set.
type glob struct {
	pat string // lowercase
	// fold: the pattern has non-ASCII letters, so names are lowercased
	// before matching (which allocates).
	fold bool
	// suffix is set for the common "*.ext" shape (no other wildcards).
	suffix string
}

func compileGlob(p string) (*glob, error) {
	g := &glob{pat: strings.ToLower(p), fold: !isASCII(p)}
	// Check the classes.
	for i := 0; i < len(g.pat); i++ {
		if g.pat[i] != '[' {
			continue
		}
		end := classEnd(g.pat, i)
		if end < 0 {
			return nil, fmt.Errorf("unclosed [ in %q", p)
		}
		i = end
	}
	if rest, ok := strings.CutPrefix(g.pat, "*"); ok && !g.fold && !strings.ContainsAny(rest, "*?[") {
		g.suffix = rest
	}
	return g, nil
}

// classEnd returns the index of the "]" closing the class at p[i], or -1.
func classEnd(p string, i int) int {
	j := i + 1
	if j < len(p) && (p[j] == '!' || p[j] == '^') {
		j++
	}
	if j < len(p) && p[j] == ']' {
		j++ // a leading ] is literal
	}
	for ; j < len(p); j++ {
		if p[j] == ']' {
			return j
		}
	}
	return -1
}

// matchClass reports whether r (lowercase) is in the class p[i:end+1].
func matchClass(p string, i, end int, r rune) bool {
	set := p[i+1 : end]
	negate := false
	if set != "" && (set[0] == '!' || set[0] == '^') {
		negate, set = true, set[1:]
	}
	in := false
	for set != "" {
		lo, w := utf8.DecodeRuneInString(set)
		set = set[w:]
		hi := lo
		if len(set) > 1 && set[0] == '-' {
			h, w2 := utf8.DecodeRuneInString(set[1:])
			hi, set = h, set[1+w2:]
		}
		if lo <= r && r <= hi {
			in = true
		}
	}
	return in != negate
}

func (g *glob) match(name string) bool {
	if g.suffix != "" {
		return len(name) >= len(g.suffix) && (substring{needle: g.suffix, ascii: true}).equal(name[len(name)-len(g.suffix):])
	}
	if g.fold {
		name = strings.ToLower(name)
	}
	p, s := g.pat, name
	px, sx := 0, 0
	starP, starS := -1, 0
	for sx < len(s) || px < len(p) {
		if px < len(p) {
			if p[px] == '*' {
				starP, starS = px, sx
				px++
				continue
			}
			if np, ns, ok := g.step(px, s, sx); ok {
				px, sx = np, ns
				continue
			}
		}
		// Backtrack: let the last * eat one more character.
		if starP >= 0 && starS < len(s) {
			_, w := utf8.DecodeRuneInString(s[starS:])
			starS += w
			px, sx = starP+1, starS
			continue
		}
		return false
	}
	return true
}

// step matches the pattern item at p[px] (not a *) against s[sx:] and
// returns the positions after it.
func (g *glob) step(px int, s string, sx int) (int, int, bool) {
	if sx >= len(s) {
		return 0, 0, false
	}
	p := g.pat
	switch p[px] {
	case '?':
		_, w := utf8.DecodeRuneInString(s[sx:])
		return px + 1, sx + w, true
	case '[':
		end := classEnd(p, px)
		r, w := utf8.DecodeRuneInString(s[sx:])
		if r < utf8.RuneSelf {
			r = rune(lowerASCII(byte(r)))
		} else {
			r = unicode.ToLower(r)
		}
		return end + 1, sx + w, matchClass(p, px, end, r)
	}
	return px + 1, sx + 1, lowerASCII(s[sx]) == p[px]
}

// equal reports whether s equals the needle, ignoring ASCII case.
func (f substring) equal(s string) bool {
	if len(s) != len(f.needle) {
		return false
	}
	for i := range len(s) {
		if lowerASCII(s[i]) != f.needle[i] {
			return false
		}
	}
	return true
}

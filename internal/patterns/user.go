package patterns

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// RuleSet is the outcome of compiling the built-in rules together with the
// user's own.
type RuleSet struct {
	Matcher *Matcher
	// UserRules is how many of the user's rules are in use.
	UserRules int
	// Errors describes what was wrong with the user's file, one message per
	// rule left out (or one for a file that is not a JSON array).
	Errors []string
}

// CompileSet compiles the built-in rules and the user's rules (user, the
// format of rules.json; // and /* */ comments are allowed), leaving out
// the rules whose IDs are in disabled. A user rule that is invalid, or
// whose ID is taken, is left out and reported in Errors; the others still
// apply. Rules()[i].User marks the user's rules. Empty user data means
// none.
func CompileSet(user []byte, disabled []string, env Env) RuleSet {
	builtin, err := splitRules(rulesJSON)
	if err != nil {
		panic(err) // the embedded rules are checked by the tests
	}
	builtin = withoutDisabled(builtin, disabled)

	var set RuleSet
	var mine []json.RawMessage
	if user = StripComments(user); len(trimSpace(user)) > 0 {
		all, err := splitRules(user)
		if err != nil {
			set.Errors = append(set.Errors, "the file is not a JSON array of rules: "+err.Error())
		}
		// Each rule is tried on top of the built-in ones and those of the
		// user's already accepted, so one bad rule does not take the
		// others down.
		for i, r := range all {
			id := ruleID(r)
			label := fmt.Sprintf("rule %d", i+1)
			if id != "" {
				label += fmt.Sprintf(" (%q)", id)
			}
			if id != "" && slices.Contains(disabled, id) {
				continue
			}
			marked, err := markUser(r)
			if err != nil {
				set.Errors = append(set.Errors, label+": "+err.Error())
				continue
			}
			if _, err := Compile(joinRules(builtin, append(slices.Clip(mine), marked)), env); err != nil {
				set.Errors = append(set.Errors, label+": "+err.Error())
				continue
			}
			mine = append(mine, marked)
		}
	}
	m, err := Compile(joinRules(builtin, mine), env)
	if err != nil {
		// Each rule compiled on its own above; together they cannot fail.
		panic(err)
	}
	set.Matcher = m
	set.UserRules = len(mine)
	return set
}

func splitRules(data []byte) ([]json.RawMessage, error) {
	var out []json.RawMessage
	err := json.Unmarshal(data, &out)
	return out, err
}

func joinRules(a, b []json.RawMessage) []byte {
	all := append(slices.Clip(a), b...)
	data, err := json.Marshal(all)
	if err != nil {
		panic(err) // raw messages that parsed once marshal again
	}
	return data
}

// ruleID returns the "id" of a raw rule, or "".
func ruleID(r json.RawMessage) string {
	var head struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(r, &head)
	return head.ID
}

func withoutDisabled(rules []json.RawMessage, disabled []string) []json.RawMessage {
	if len(disabled) == 0 {
		return rules
	}
	out := make([]json.RawMessage, 0, len(rules))
	for _, r := range rules {
		if !slices.Contains(disabled, ruleID(r)) {
			out = append(out, r)
		}
	}
	return out
}

// markUser sets "user": true on a raw rule, which must be an object.
func markUser(r json.RawMessage) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(r, &obj); err != nil || obj == nil {
		return nil, errors.New("not a JSON object")
	}
	obj["user"] = json.RawMessage("true")
	return json.Marshal(obj)
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n') {
		b = b[1:]
	}
	return b
}

// StripComments removes // line comments and /* */ block comments outside
// JSON strings, keeping line breaks so that error positions stay right.
func StripComments(data []byte) []byte {
	// A byte order mark, which Windows editors may write, is no JSON.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	out := make([]byte, 0, len(data))
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case inString:
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i < len(data) && (data[i] != '*' || i+1 >= len(data) || data[i+1] != '/') {
				if data[i] == '\n' {
					out = append(out, '\n')
				}
				i++
			}
			i++ // the closing '/'
		default:
			out = append(out, c)
		}
	}
	return out
}

// ExampleUserRules is written to a new user rules file: a commented
// example of the format.
const ExampleUserRules = `// Cleanup rules of your own for DiskVis. They use the format of the
// built-in rules (internal/patterns/rules.json in the DiskVis sources);
// comments like this one are allowed. DiskVis reads this file when a scan
// starts, and Settings > Cleanup reports rules it could not use.
//
// Each rule needs an "id" (unique, not one of the built-in ones), a
// "name", a "description" and a "safety": "safe" (regenerated by itself),
// "rebuildable" (needs a reinstall or rebuild) or "review" (look first).
// "match" says what it recognizes; any of these:
//   "dirs":  folder names, optionally with "markers" (names or "*.ext"
//            that must be beside the folder) and "inside" (names that must
//            be in it)
//   "files": file names or "*.ext", optionally with "minSize" in bytes
//   "paths": absolute paths per OS ("windows", "darwin", "linux", "unix");
//            "~" is your home folder, ${VAR} an environment variable
//   "os":    the systems the rule applies to, e.g. ["windows"]
[
  // {
  //   "id": "my-render-cache",
  //   "name": "Render cache",
  //   "category": "cache",
  //   "safety": "safe",
  //   "description": "Frames my video editor renders again when needed.",
  //   "match": { "dirs": ["render-cache"], "markers": ["*.prproj"] }
  // }
]
`

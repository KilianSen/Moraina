package patterns

import (
	"strings"
	"testing"
)

func ruleIDs(m *Matcher) map[string]Rule {
	out := map[string]Rule{}
	for _, r := range m.Rules() {
		out[r.ID] = r
	}
	return out
}

func TestCompileSetUserRules(t *testing.T) {
	env := Env{GOOS: "linux", Home: "/home/u"}
	user := []byte(`// my rules
[
  /* a good one */
  {"id": "mine", "name": "Mine", "category": "cache", "safety": "safe",
   "description": "a // not a comment", "match": {"dirs": ["my-cache"]}},
  {"id": "node-modules", "name": "dup", "safety": "safe", "description": "x"},
  {"id": "bad-safety", "name": "B", "safety": "maybe", "description": "x"},
  42
]`)
	set := CompileSet(user, []string{"rust-target"}, env)
	if set.UserRules != 1 {
		t.Fatalf("UserRules = %d, errors %q", set.UserRules, set.Errors)
	}
	if len(set.Errors) != 3 {
		t.Fatalf("errors = %q, want 3", set.Errors)
	}
	for i, want := range []string{"node-modules", "bad-safety", "rule 4"} {
		if !strings.Contains(set.Errors[i], want) {
			t.Errorf("error %d = %q, want it to mention %q", i, set.Errors[i], want)
		}
	}
	rules := ruleIDs(set.Matcher)
	mine, ok := rules["mine"]
	if !ok || !mine.User || mine.Description != "a // not a comment" {
		t.Fatalf("user rule = %+v, %v", mine, ok)
	}
	if rules["node-modules"].User {
		t.Error("the built-in rule was replaced")
	}
	if _, ok := rules["rust-target"]; ok {
		t.Error("disabled rule still compiled")
	}
	self, tags := set.Matcher.Match("/home/u/p", ls("my-cache/"))
	if self != 0 || len(tags) != 1 || tags[0] != mine.Tag {
		t.Errorf("Match = %d, %v; want tag %d", self, tags, mine.Tag)
	}
}

func TestCompileSetBadFile(t *testing.T) {
	set := CompileSet([]byte(`{"id": "x"}`), nil, Env{GOOS: "linux"})
	if len(set.Errors) != 1 || set.UserRules != 0 || set.Matcher == nil {
		t.Fatalf("got %+v", set)
	}
	if empty := CompileSet([]byte(ExampleUserRules), nil, Env{GOOS: "windows"}); len(empty.Errors) != 0 {
		t.Fatalf("the example file has errors: %q", empty.Errors)
	}
}

// A rules file saved with a byte order mark (Windows editors) is read.
func TestCompileSetBOM(t *testing.T) {
	user := []byte("\xef\xbb\xbf" + `[{"id": "mine", "name": "Mine", "category": "cache", "safety": "safe", "description": "d", "match": {"dirs": ["my-cache"]}}]`)
	if set := CompileSet(user, nil, Env{GOOS: "linux", Home: "/home/u"}); set.UserRules != 1 || len(set.Errors) != 0 {
		t.Fatalf("UserRules = %d, errors %q", set.UserRules, set.Errors)
	}
}

func TestStripComments(t *testing.T) {
	in := "[\"a//b\", /* x\ny */ \"c\\\"//\"] // end"
	want := "[\"a//b\", \n \"c\\\"//\"] "
	if got := string(StripComments([]byte(in))); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

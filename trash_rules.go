package main

import (
	"fmt"

	"moraina/internal/patterns"
	"moraina/internal/scan"
)

// checkNoTrash refuses items that a cleanup rule marks noTrash (virtual
// disks, Windows.old, model stores, the Recycle Bin, …), and anything
// inside such a match: those are cleaned up with the rule's own command,
// never by moving files to the trash. The Cleanup tab hides its buttons
// for them; this keeps the tree, search and selection actions in line.
func checkNoTrash(sc *scan.Scan, id uint32, it scan.Item) error {
	rules := sc.Tree.Rules()
	noTrash := func(tag patterns.Tag) (patterns.Rule, bool) {
		if tag == 0 || int(tag) > len(rules) {
			return patterns.Rule{}, false
		}
		r := rules[tag-1]
		return r, r.NoTrash
	}
	if r, ok := noTrash(it.Tag); ok {
		return fmt.Errorf("%s is %s: Moraina does not move it to the trash; clean it up as the Cleanup tab describes", it.Name, r.Name)
	}
	for _, a := range sc.Tree.Ancestors(id) {
		if a == id {
			continue
		}
		n, ok := sc.Tree.Node(a)
		if !ok {
			continue
		}
		if r, ok := noTrash(n.Tag); ok {
			return fmt.Errorf("%s is inside %s (%s): Moraina does not move it to the trash; clean it up as the Cleanup tab describes", it.Name, n.Name, r.Name)
		}
	}
	return nil
}

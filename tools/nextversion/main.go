// Command nextversion prints the CalVer version (YYYY.M.N) the next release
// gets, from the tags read on standard input, one per line (as
// `git tag --list 'v*'` prints them): the current UTC month's highest
// release counter plus one, or 0 for the month's first release. The
// auto-release workflow tags the merge into master with "v" and it.
//
//	git tag --list 'v*' | go run ./tools/nextversion
package main

import (
	"bufio"
	"fmt"
	"os"
	"time"

	"moraina/internal/update"
)

func main() {
	var tags []string
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		tags = append(tags, sc.Text())
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "nextversion:", err)
		os.Exit(1)
	}
	fmt.Println(update.NextVersion(tags, time.Now()))
}

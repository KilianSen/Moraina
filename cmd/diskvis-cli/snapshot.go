package main

import (
	"bufio"
	"context"
	"io"
	"path/filepath"
	"strings"

	"diskvis/internal/scan"
	"diskvis/internal/snapshot"
)

// saveSnapshot writes the finished scan s to path, or to stdout for "-":
//
//	ssh server diskvis-cli scan --snapshot - /data > nas.diskvis
//
// (In Windows PowerShell 5, ">" re-encodes binary output; use a file path
// there.) A file path without an extension gets .diskvis.
func saveSnapshot(ctx context.Context, s *scan.Scan, path string, stdout io.Writer) error {
	meta := snapshot.MetaFor(s, "diskvis-cli "+currentVersion())
	if path == "-" {
		bw := bufio.NewWriterSize(stdout, 256<<10)
		if err := snapshot.Write(ctx, bw, s.Tree, meta); err != nil {
			return err
		}
		return bw.Flush()
	}
	if filepath.Ext(path) == "" && !strings.HasSuffix(path, ".") {
		path += snapshot.Ext
	}
	return snapshot.WriteFile(ctx, path, s.Tree, meta)
}

package main

import (
	"bufio"
	"context"
	"io"
	"path/filepath"
	"strings"

	"moraina/internal/scan"
	"moraina/internal/snapshot"
)

// saveSnapshot writes the finished scan s to path, or to stdout for "-":
//
//	ssh server moraina-cli scan --snapshot - /data > nas.moraina
//
// (In Windows PowerShell 5, ">" re-encodes binary output; use a file path
// there.) A file path without an extension gets .moraina.
func saveSnapshot(ctx context.Context, s *scan.Scan, path string, stdout io.Writer) error {
	meta := snapshot.MetaFor(s, "moraina-cli "+currentVersion())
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
	return snapshot.SaveFile(ctx, path, s.Tree, meta)
}

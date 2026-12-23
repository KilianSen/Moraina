package snapshot

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"diskvis/internal/scan"
)

// Level is the gzip compression level snapshots are written with. Level 1
// is about three times faster than the default and only slightly larger,
// because varint records leave little for the slower levels to find.
var Level = gzip.BestSpeed

// Write saves the tree with meta to w, streaming: memory use does not grow
// with the size of the tree. The tree is read-locked while it is written.
func Write(ctx context.Context, w io.Writer, t *scan.Tree, meta Meta) error {
	head, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if len(head) > maxMeta {
		return errors.New("snapshot metadata too large")
	}
	var fixed [16]byte
	copy(fixed[:], magic)
	binary.LittleEndian.PutUint16(fixed[8:], major)
	binary.LittleEndian.PutUint16(fixed[10:], minor)
	binary.LittleEndian.PutUint32(fixed[12:], uint32(len(head)))
	if _, err := w.Write(fixed[:]); err != nil {
		return err
	}
	if _, err := w.Write(head); err != nil {
		return err
	}

	zw, err := gzip.NewWriterLevel(w, Level)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(zw, 64<<10)
	e := encoder{w: bw}
	if err := t.Export(ctx, e.record); err != nil {
		return err
	}
	e.uvarint(e.count)
	e.bytes(trailerMark)
	if err := bw.Flush(); err != nil {
		return err
	}
	return zw.Close()
}

// encoder writes records to a buffered writer, which keeps the first error.
type encoder struct {
	w     *bufio.Writer
	buf   [binary.MaxVarintLen64]byte
	mtime int64
	count uint64
}

func (e *encoder) uvarint(v uint64) {
	n := binary.PutUvarint(e.buf[:], v)
	_, _ = e.w.Write(e.buf[:n])
}

func (e *encoder) varint(v int64) {
	n := binary.PutVarint(e.buf[:], v)
	_, _ = e.w.Write(e.buf[:n])
}

func (e *encoder) bytes(s string) { _, _ = e.w.WriteString(s) }

func (e *encoder) record(rec *scan.Record) error {
	bits := uint64(rec.Flags & recFlagsMask)
	if rec.Flags&scan.RecFollowed != 0 {
		bits |= bitFollowed
	}
	if rec.Tag != 0 {
		bits |= bitTag
	}
	if rec.LinkTarget != "" {
		bits |= bitTarget
	}
	e.uvarint(bits)
	name := rec.Name
	if e.count == 0 {
		name = "" // the root's name is its path, which the metadata holds
	}
	e.uvarint(uint64(len(name)))
	e.bytes(name)
	e.varint(rec.MTime - e.mtime)
	e.mtime = rec.MTime
	if rec.Tag != 0 {
		e.uvarint(uint64(rec.Tag))
	}
	if rec.LinkTarget != "" {
		e.uvarint(uint64(len(rec.LinkTarget)))
		e.bytes(rec.LinkTarget)
	}
	if rec.Flags&scan.RecDir != 0 {
		e.uvarint(uint64(rec.Children))
	} else {
		e.uvarint(uint64(max(rec.Size, 0)))
		e.varint(rec.Alloc - rec.Size)
	}
	e.count++
	// A write error is kept by the bufio.Writer; stop at the first one.
	_, err := e.w.Write(nil)
	return err
}

// WriteFile saves the tree to path, through a temporary file in the same
// folder that replaces path only once it is complete.
func WriteFile(ctx context.Context, path string, t *scan.Tree, meta Meta) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".diskvis-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	bw := bufio.NewWriterSize(f, 256<<10)
	err = Write(ctx, bw, t, meta)
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = f.Close()
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	return err
}

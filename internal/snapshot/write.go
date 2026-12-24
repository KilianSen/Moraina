package snapshot

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"

	"moraina/internal/fsutil"
	"moraina/internal/scan"
)

// Level is the gzip compression level snapshots are written with. Level 1
// is about three times faster than the default and only slightly larger,
// because varint records leave little for the slower levels to find.
var Level = gzip.BestSpeed

// Write saves the tree with meta to w, streaming: memory use does not grow
// with the size of the tree. The tree is read-locked while it is written.
// The file is not sealed (only WriteFile seals).
func Write(ctx context.Context, w io.Writer, t *scan.Tree, meta Meta) error {
	meta.Seal = ""
	_, err := encode(ctx, w, t, meta, nil)
	return err
}

// encode saves the tree with meta to w and returns the header's metadata.
// If body is not nil, the compressed records are also written to it.
func encode(ctx context.Context, w io.Writer, t *scan.Tree, meta Meta, body io.Writer) ([]byte, error) {
	head, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if len(head) > maxMeta {
		return nil, errors.New("snapshot metadata too large")
	}
	var fixed [16]byte
	copy(fixed[:], magic)
	binary.LittleEndian.PutUint16(fixed[8:], major)
	binary.LittleEndian.PutUint16(fixed[10:], minor)
	binary.LittleEndian.PutUint32(fixed[12:], uint32(len(head)))
	if _, err := w.Write(fixed[:]); err != nil {
		return nil, err
	}
	if _, err := w.Write(head); err != nil {
		return nil, err
	}

	out := w
	if body != nil {
		out = io.MultiWriter(w, body)
	}
	zw, err := gzip.NewWriterLevel(out, Level)
	if err != nil {
		return nil, err
	}
	bw := bufio.NewWriterSize(zw, 64<<10)
	e := encoder{w: bw}
	if err := t.Export(ctx, e.record); err != nil {
		return nil, err
	}
	e.uvarint(e.count)
	e.bytes(trailerMark)
	if err := bw.Flush(); err != nil {
		return nil, err
	}
	return head, zw.Close()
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
	if rec.Flags&scan.RecLinked != 0 {
		bits |= bitLinked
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
// folder that replaces path only once it is complete and flushed to disk.
// A scan MetaFor trusts is sealed (see seal.go). The file is private to
// the user: for files in the config folder.
func WriteFile(ctx context.Context, path string, t *scan.Tree, meta Meta) error {
	return writeFile(ctx, path, t, meta, 0o600)
}

// SaveFile is WriteFile for a file saved where the user chose: it gets the
// permissions of the file it replaces, or those the umask gives new files,
// and saving over a link writes the file the link points to.
func SaveFile(ctx context.Context, path string, t *scan.Tree, meta Meta) error {
	path = fsutil.SaveTarget(path)
	return writeFile(ctx, path, t, meta, fsutil.SaveMode(path))
}

func writeFile(ctx context.Context, path string, t *scan.Tree, meta Meta, mode os.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".moraina-*.tmp")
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
	var key []byte
	if meta.trusted {
		key = sealKey()
	}
	meta.Seal = ""
	var body hash.Hash
	if key != nil {
		meta.Seal = sealPlaceholder
		body = sha256.New()
	}
	bw := bufio.NewWriterSize(f, 256<<10)
	var head []byte
	if body != nil {
		head, err = encode(ctx, bw, t, meta, body)
	} else {
		head, err = encode(ctx, bw, t, meta, nil)
	}
	if err == nil {
		err = bw.Flush()
	}
	if err == nil && body != nil {
		err = writeSeal(f, head, sealOf(key, minor, meta, body.Sum(nil)))
	}
	if err == nil && mode != 0o600 {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		err = f.Close()
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	return err
}

// writeSeal writes seal over the placeholder in the header of f, whose
// metadata is head.
func writeSeal(f *os.File, head []byte, seal string) error {
	i := bytes.LastIndex(head, []byte(`"seal":"`+sealPlaceholder+`"`))
	if i < 0 || len(seal) != sealLen {
		return errors.New("snapshot: cannot seal the file")
	}
	_, err := f.WriteAt([]byte(seal), int64(16+i+len(`"seal":"`)))
	return err
}

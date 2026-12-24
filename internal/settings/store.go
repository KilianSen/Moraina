package settings

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"moraina/internal/configdir"
	"moraina/internal/fsutil"
)

// FileName is the name of the settings file in the config folder.
const FileName = "settings.json"

// DefaultPath returns where the settings are stored (see configdir.Dir).
func DefaultPath() (string, error) {
	return configdir.File(FileName)
}

// Store keeps the settings in memory and in their file. It is safe for
// concurrent use.
type Store struct {
	mu   sync.Mutex
	path string // "" keeps the settings in memory only
	cur  Settings
	// raw is the file as last read or written, so that keys this version
	// does not know (written by a newer Moraina, or sections not yet
	// implemented) survive a save.
	raw map[string]any
	// fileVersion is the version found in the file, kept if newer than ours.
	fileVersion int
	// broken is set when the file could not be parsed: it is backed up
	// before it is first overwritten.
	broken bool
}

// Open loads the settings at path. The store is always usable: if the file
// is missing it starts from the defaults; if it cannot be read or parsed,
// the error is returned along with a store holding the defaults, and the
// unreadable file is backed up (as settings.json.bad) before the first save
// replaces it. An empty path keeps the settings in memory only.
func Open(path string) (*Store, error) {
	s := &Store{path: path, cur: Defaults(), raw: map[string]any{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config folder
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return s, err
	}
	cur, raw, version, err := Decode(data)
	if err != nil {
		s.broken = true
		return s, fmt.Errorf("settings: %s: %w", path, err)
	}
	s.cur, s.raw, s.fileVersion = cur, raw, version
	return s, nil
}

// Decode parses a settings file leniently: each value that is missing or
// cannot be read as its type keeps its default, then everything is
// normalized. It fails only if data is not a JSON object. It also returns
// the file as a generic map and the version the file claims.
func Decode(data []byte) (s Settings, raw map[string]any, version int, err error) {
	s = Defaults()
	// Notepad and PowerShell may save UTF-8 with a byte order mark.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if err := json.Unmarshal(data, &raw); err != nil {
		return s, nil, 0, err
	}
	if raw == nil {
		return s, nil, 0, errors.New("not a JSON object")
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(data, &fields) // cannot fail: data is an object
	if v, ok := fields["version"]; ok {
		_ = json.Unmarshal(v, &version)
	}
	migrate(fields, version)
	decodeStruct(fields, reflect.ValueOf(&s).Elem())
	return Normalize(s), raw, version, nil
}

// migrate converts the fields of an older format in place. Version 1 is the
// first; files without a version are read as version 1.
func migrate(map[string]json.RawMessage, int) {}

// decodeStruct sets each field of v (a struct) from fields, by its JSON
// name, recursing into nested structs. A value that does not fit is
// skipped, leaving the field as it was.
func decodeStruct(fields map[string]json.RawMessage, v reflect.Value) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || !f.IsExported() {
			continue
		}
		data, ok := fields[name]
		if !ok {
			continue
		}
		fv := v.Field(i)
		if fv.Kind() == reflect.Struct {
			var sub map[string]json.RawMessage
			if json.Unmarshal(data, &sub) == nil {
				decodeStruct(sub, fv)
			}
			continue
		}
		p := reflect.New(f.Type)
		if json.Unmarshal(data, p.Interface()) == nil {
			fv.Set(p.Elem())
		}
	}
}

// Path returns the file the store writes, "" for none.
func (s *Store) Path() string { return s.path }

// Get returns the current settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.Clone()
}

// Set normalizes v, makes it current and saves it. Scan.LastPath is not
// taken from v. The returned settings are the normalized ones; they are
// current even if saving failed, which the error reports.
func (s *Store) Set(v Settings) (Settings, error) {
	return s.Update(func(cur *Settings) {
		last := cur.Scan.LastPath
		*cur = v.Clone()
		cur.Scan.LastPath = last
	})
}

// Update changes the settings with fn, normalizes and saves them.
//
// Another Moraina may use the same file (one running as administrator
// beside a normal one): the file is read again under a lock before it is
// written, and only the settings fn changed are written over what it
// holds then, so that one process does not undo what the other saved
// since. The returned settings include the other's changes.
func (s *Store) Update(fn func(*Settings)) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur.Clone()
	fn(&next)
	next = Normalize(next)
	if s.path == "" {
		s.cur = next
		return next.Clone(), nil
	}
	release := fsutil.Lock(s.path)
	defer release()
	s.cur = s.mergeFile(s.cur, next)
	return s.cur.Clone(), s.save()
}

// mergeFile returns the settings in the file with the changes from old to
// next made to them, and takes the file's unknown keys and version. If the
// file is missing or cannot be read, next is all there is. Caller holds
// s.mu and the file lock.
func (s *Store) mergeFile(old, next Settings) Settings {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return next
	}
	disk, raw, version, err := Decode(data)
	if err != nil {
		return next
	}
	s.raw, s.fileVersion, s.broken = raw, version, false
	before, err1 := toMap(old)
	after, err2 := toMap(next)
	base, err3 := toMap(disk)
	if err := errors.Join(err1, err2, err3); err != nil {
		return next
	}
	changes := diff(before, after)
	if len(changes) == 0 {
		return disk
	}
	merged, err := json.Marshal(merge(base, changes))
	if err != nil {
		return next
	}
	out, _, _, err := Decode(merged)
	if err != nil {
		return next
	}
	return out
}

// diff returns the keys of after whose values differ from before's, as a
// map merge can write over another; objects are compared key by key. A
// key after lacks is null in the result.
func diff(before, after map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range after {
		if bm, ok := before[k].(map[string]any); ok {
			if am, ok := v.(map[string]any); ok {
				if d := diff(bm, am); len(d) > 0 {
					out[k] = d
				}
				continue
			}
		}
		if old, ok := before[k]; !ok || !reflect.DeepEqual(old, v) {
			out[k] = v
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			out[k] = nil
		}
	}
	return out
}

// Reset restores the defaults, keeping only the last scanned folder.
func (s *Store) Reset() (Settings, error) {
	return s.Update(func(cur *Settings) {
		last := cur.Scan.LastPath
		*cur = Defaults()
		cur.Scan.LastPath = last
	})
}

// save writes s.cur over the keys of s.raw. Caller holds s.mu.
func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	known, err := toMap(s.cur)
	if err != nil {
		return err
	}
	merged := merge(s.raw, known)
	merged["version"] = max(s.fileVersion, CurrentVersion)
	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if s.broken {
		// Keep what could not be read, for the user to look at.
		_ = os.Rename(s.path, s.path+".bad")
		s.broken = false
	}
	if err := WriteAtomic(s.path, data); err != nil {
		return err
	}
	s.raw = merged
	return nil
}

// toMap converts v to the generic form json.Unmarshal produces.
func toMap(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// merge returns a copy of base with over's values written over it; objects
// present in both are merged key by key, so unknown keys nested in known
// sections survive too.
func merge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	maps.Copy(out, base)
	for k, v := range over {
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = merge(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// WriteAtomic writes data to path through a temporary file in the same
// folder and a rename, creating the folder: a crash mid-write never leaves
// half a file behind.
func WriteAtomic(path string, data []byte) error {
	return WriteAtomicFunc(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// WriteAtomicFunc is WriteAtomic for data that write streams (a large
// report), so that it need not be held in memory. If write fails, path
// is left as it was. The file is private to the user: for files in the
// config folder.
func WriteAtomicFunc(path string, write func(w io.Writer) error) error {
	return writeAtomic(path, 0o600, write)
}

// SaveAtomicFunc is WriteAtomicFunc for a file saved where the user chose
// (an export): it gets the permissions of the file it replaces, or those
// the umask gives new files, and saving over a link writes the file the
// link points to.
func SaveAtomicFunc(path string, write func(w io.Writer) error) error {
	path = fsutil.SaveTarget(path)
	return writeAtomic(path, fsutil.SaveMode(path), write)
}

func writeAtomic(path string, mode os.FileMode, write func(w io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(tmp, 256<<10)
	werr := write(bw)
	if werr == nil {
		werr = bw.Flush()
	}
	var merr error
	if werr == nil && mode != 0o600 {
		merr = tmp.Chmod(mode)
	}
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, merr, serr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

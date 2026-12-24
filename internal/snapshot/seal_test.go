package snapshot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moraina/internal/configdir"
)

// splitFile cuts a snapshot into its metadata and its compressed body.
func splitFile(t *testing.T, data []byte) (meta map[string]any, body []byte) {
	t.Helper()
	n := binary.LittleEndian.Uint32(data[12:16])
	if err := json.Unmarshal(data[16:16+n], &meta); err != nil {
		t.Fatal(err)
	}
	return meta, data[16+n:]
}

// joinFile builds a snapshot from metadata and a compressed body.
func joinFile(t *testing.T, meta map[string]any, body []byte) []byte {
	t.Helper()
	head, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	var fixed [16]byte
	copy(fixed[:], magic)
	binary.LittleEndian.PutUint16(fixed[8:], major)
	binary.LittleEndian.PutUint16(fixed[10:], minor)
	binary.LittleEndian.PutUint32(fixed[12:], uint32(len(head)))
	return append(append(fixed[:], head...), body...)
}

// sealed reports whether the file at path reads back sealed.
func sealed(t *testing.T, path string) bool {
	t.Helper()
	_, m, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return m.Sealed
}

// Only a file this installation wrote, unchanged, reads back as sealed:
// not one whose metadata or records were edited, not one sealed with
// another installation's key, not an untrusted scan's.
func TestSeal(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	ctx := context.Background()
	dir := t.TempDir()
	sc := scanDir(t, sampleTree(t))
	meta := MetaFor(sc, "test")
	path := filepath.Join(dir, "ours"+Ext)
	if err := WriteFile(ctx, path, sc.Tree, meta); err != nil {
		t.Fatal(err)
	}
	if !sealed(t, path) {
		t.Fatal("our own file is not sealed")
	}
	m, _ := ReadMeta(path)
	if len(m.Seal) != sealLen || m.Seal == sealPlaceholder || m.InstallID != "" {
		t.Fatalf("seal %q, install ID %q", m.Seal, m.InstallID)
	}
	// A copy is the same file.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, b []byte) string {
		p := filepath.Join(dir, name+Ext)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if !sealed(t, put("copy", data)) {
		t.Error("a copy is not sealed")
	}
	// Saved where the user chose, it is sealed too.
	shared := filepath.Join(dir, "shared"+Ext)
	if err := SaveFile(ctx, shared, sc.Tree, meta); err != nil {
		t.Fatal(err)
	}
	if !sealed(t, shared) {
		t.Error("a saved file is not sealed")
	}

	// The metadata spelled differently (keys reordered) is the same.
	fields, body := splitFile(t, data)
	if !sealed(t, put("respelled", joinFile(t, fields, body))) {
		t.Error("reordered metadata is not sealed")
	}
	// Edited metadata: the totals inflated, the seal kept.
	fields["bytes"] = 400_000_000_000
	if sealed(t, put("meta", joinFile(t, fields, body))) {
		t.Error("edited metadata still sealed")
	}
	// The same metadata (and seal) over the records of another folder.
	otherRoot := sampleTree(t)
	write(t, filepath.Join(otherRoot, "b", "extra.bin"), 9_000)
	other := scanDir(t, otherRoot)
	var buf bytes.Buffer
	if err := Write(ctx, &buf, other.Tree, MetaFor(other, "test")); err != nil {
		t.Fatal(err)
	}
	_, otherBody := splitFile(t, buf.Bytes())
	fields, _ = splitFile(t, data)
	if sealed(t, put("body", joinFile(t, fields, otherBody))) {
		t.Error("other records still sealed")
	}
	// A seal of the right form made up.
	fields["seal"] = strings.Repeat("ab", 32)
	if sealed(t, put("made-up", joinFile(t, fields, body))) {
		t.Error("a made-up seal is accepted")
	}
	// Write (to any writer) does not seal.
	if bytes.Contains(buf.Bytes(), []byte(`"seal"`)) {
		t.Error("Write sealed the file")
	}
	// A scan from elsewhere is not sealed when saved again.
	untrusted := meta
	untrusted.trusted = false
	again := filepath.Join(dir, "again"+Ext)
	if err := WriteFile(ctx, again, sc.Tree, untrusted); err != nil {
		t.Fatal(err)
	}
	if sealed(t, again) {
		t.Error("an untrusted scan was sealed")
	}

	// Another installation (another config folder) has another key.
	t.Setenv(configdir.EnvOverride, t.TempDir())
	if sealed(t, path) {
		t.Error("sealed for another installation")
	}
}

// With sealing off, nothing is sealed and no seal is trusted.
func TestDisableSeal(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	sc := scanDir(t, sampleTree(t))
	path := filepath.Join(t.TempDir(), "s"+Ext)
	if err := WriteFile(context.Background(), path, sc.Tree, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	DisableSeal()
	defer sealOff.Store(false)
	if sealed(t, path) {
		t.Error("a seal is trusted with sealing off")
	}
	off := filepath.Join(t.TempDir(), "off"+Ext)
	if err := WriteFile(context.Background(), off, sc.Tree, MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	if m, _ := ReadMeta(off); m.Seal != "" {
		t.Error("sealed with sealing off")
	}
}

// Keys derived for a purpose are stable per installation, differ by
// purpose and installation, and are not the sealing secret.
func TestDeriveKey(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	a, ok := DeriveKey("single-instance")
	b, _ := DeriveKey("single-instance")
	c, _ := DeriveKey("other")
	if !ok || a != b || a == c || a == [32]byte{} {
		t.Fatalf("keys %x %x %x", a, b, c)
	}
	if bytes.Equal(a[:], sealKey()) {
		t.Error("the derived key is the secret")
	}
	t.Setenv(configdir.EnvOverride, t.TempDir())
	if d, _ := DeriveKey("single-instance"); d == a {
		t.Error("another installation derives the same key")
	}
}

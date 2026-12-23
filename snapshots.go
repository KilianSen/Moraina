package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"diskvis/internal/scan"
	"diskvis/internal/snapshot"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Saved scans ("snapshots"): saving the current scan, opening one instead
// of scanning, autosaving every finished scan, and comparing the current
// scan with an earlier one. The file format is internal/snapshot's.

// EventSnapshots is emitted when the list of saved scans changed (a scan
// was autosaved), so the frontend can refresh RecentScans.
const EventSnapshots = "snapshots:changed"

// EventFilesDropped carries the paths of files dropped onto the window.
const EventFilesDropped = "window:files-dropped"

func init() {
	application.RegisterEvent[string](EventSnapshots)
	application.RegisterEvent[[]string](EventFilesDropped)
}

// snapshotExt is the extension of saved scans.
const snapshotExt = snapshot.Ext

// envConfigDir overrides where DiskVis keeps its files (tests, portable
// use). The settings store uses the same variable.
const envConfigDir = "DISKVIS_CONFIG_DIR"

// snapshotConfigDir is DiskVis's folder in the user's config dir, or
// $DISKVIS_CONFIG_DIR.
func snapshotConfigDir() (string, error) {
	if dir := os.Getenv(envConfigDir); dir != "" {
		return dir, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "DiskVis"), nil
}

// autosaveDir is where finished scans are saved automatically.
func autosaveDir() (string, error) {
	dir, err := snapshotConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "scans"), nil
}

// SnapshotSettings are the options of saved scans. They belong in the
// settings store: it calls SetSnapshotSettings at startup and on change.
type SnapshotSettings struct {
	// Autosave saves every scan that finishes (not stopped ones, not
	// opened ones) to the config dir, for Recent scans and comparing.
	Autosave bool `json:"autosave"`
	// AutosaveKeep is how many autosaved scans are kept per folder.
	AutosaveKeep int `json:"autosaveKeep"`
}

// DefaultSnapshotSettings are used until SetSnapshotSettings is called.
var DefaultSnapshotSettings = SnapshotSettings{Autosave: true, AutosaveKeep: 10}

// snapshots is the DiskService's state for saved scans.
type snapshots struct {
	mu       sync.Mutex
	settings *SnapshotSettings // nil: DefaultSnapshotSettings
	// autosaved maps a scan generation to the file it was autosaved to.
	autosaved map[int]string
	diff      *scan.Diff
	compare   CompareInfo
	// saving counts autosaves in progress (tests wait for them).
	saving sync.WaitGroup
}

// SnapshotSettings returns the options of saved scans.
func (s *DiskService) SnapshotSettings() SnapshotSettings {
	s.snap.mu.Lock()
	defer s.snap.mu.Unlock()
	if s.snap.settings == nil {
		return DefaultSnapshotSettings
	}
	return *s.snap.settings
}

// SetSnapshotSettings changes the options of saved scans. AutosaveKeep is
// clamped to 1..1000.
func (s *DiskService) SetSnapshotSettings(v SnapshotSettings) {
	v.AutosaveKeep = min(max(v.AutosaveKeep, 1), 1000)
	s.snap.mu.Lock()
	s.snap.settings = &v
	s.snap.mu.Unlock()
}

// RecentScan describes a saved scan for the lists of recent scans and
// baselines.
type RecentScan struct {
	Path     string `json:"path"`
	RootPath string `json:"rootPath"`
	Host     string `json:"host"`
	OS       string `json:"os"`
	// TakenAt is when the scan was made, in unix milliseconds.
	TakenAt   int64 `json:"takenAt"`
	Files     int64 `json:"files"`
	Dirs      int64 `json:"dirs"`
	Bytes     int64 `json:"bytes"`
	Alloc     int64 `json:"alloc"`
	Cancelled bool  `json:"cancelled"`
	// Autosave: saved automatically, in the config dir.
	Autosave bool `json:"autosave"`
	// Remote: made on another computer.
	Remote bool `json:"remote"`
}

func recentScan(path string, m *snapshot.Meta, autosave bool) RecentScan {
	return RecentScan{
		Path: path, RootPath: m.RootPath, Host: m.Host, OS: m.OS, TakenAt: m.TakenAt,
		Files: m.Files, Dirs: m.Dirs, Bytes: m.Bytes, Alloc: m.Alloc, Cancelled: m.Cancelled,
		Autosave: autosave, Remote: !snapshot.IsLocal(m.Host),
	}
}

// rootKey groups the autosaves of one folder: a readable part of the path
// and a hash of all of it (ignoring case where the system does).
func rootKey(root string) string {
	key := root
	if snapshot.FoldCase(runtime.GOOS) {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return -1
	}, filepath.Base(root))
	if len([]rune(name)) > 24 {
		name = string([]rune(name)[:24])
	}
	if name == "" {
		name = "root"
	}
	return name + "-" + hex.EncodeToString(sum[:4])
}

// sameRoot reports whether two scan roots are the same folder.
func sameRoot(a, b string) bool {
	if snapshot.FoldCase(runtime.GOOS) {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// scanFinished is called once when a scan stops. A finished live scan is
// autosaved in the background if that is on.
func (s *DiskService) scanFinished(sc *scan.Scan) {
	if sc.Origin() != nil || sc.Progress().Cancelled || !s.SnapshotSettings().Autosave {
		return
	}
	s.snap.saving.Go(func() {
		path, err := s.autosave(sc)
		if err != nil {
			if app := application.Get(); app != nil {
				app.Logger.Warn("autosave failed", "error", err)
			}
			return
		}
		if app := application.Get(); app != nil {
			app.Event.Emit(EventSnapshots, path)
		}
	})
}

// autosave saves sc to the autosave folder and deletes the oldest autosaves
// of its folder beyond the number to keep.
func (s *DiskService) autosave(sc *scan.Scan) (string, error) {
	<-sc.Idle()
	dir, err := autosaveDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	key := rootKey(sc.Tree.RootPath)
	path := filepath.Join(dir, key+"-"+sc.StartedAt().Format("20060102-150405.000")+snapshot.Ext)
	if err := snapshot.WriteFile(context.Background(), path, sc.Tree, snapshot.MetaFor(sc, "DiskVis "+version)); err != nil {
		return "", err
	}
	s.snap.mu.Lock()
	if s.snap.autosaved == nil {
		s.snap.autosaved = map[int]string{}
	}
	s.snap.autosaved[sc.Generation] = path
	s.snap.mu.Unlock()
	pruneAutosaves(dir, key, s.SnapshotSettings().AutosaveKeep)
	return path, nil
}

// pruneAutosaves keeps the newest keep autosaves whose names start with key.
func pruneAutosaves(dir, key string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var mine []string
	for _, e := range entries {
		n := e.Name()
		// The key ends in a hash, so a prefix match cannot hit another folder.
		if strings.HasPrefix(n, key+"-") && strings.HasSuffix(n, snapshot.Ext) {
			mine = append(mine, n)
		}
	}
	slices.Sort(mine) // by time: the names end in a sortable timestamp
	for _, n := range mine[:max(len(mine)-keep, 0)] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}

// recentFile lists the scans the user saved or opened outside the autosave
// folder, newest first.
func recentFile() (string, error) {
	dir, err := snapshotConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "recent-scans.json"), nil
}

// maxRecent is how many saved or opened files are remembered.
const maxRecent = 20

// recentMu guards the recent-scans file.
var recentMu sync.Mutex

func readRecent() []string {
	path, err := recentFile()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config dir
	if err != nil {
		return nil
	}
	var list []string
	_ = json.Unmarshal(data, &list)
	return list
}

// addRecent remembers a saved or opened snapshot file (not an autosave).
func addRecent(file string) {
	if dir, err := autosaveDir(); err == nil && filepath.Dir(file) == dir {
		return
	}
	recentMu.Lock()
	defer recentMu.Unlock()
	list := slices.DeleteFunc(readRecent(), func(p string) bool { return sameRoot(p, file) })
	list = append([]string{file}, list...)
	list = list[:min(len(list), maxRecent)]
	path, err := recentFile()
	if err != nil {
		return
	}
	data, _ := json.Marshal(list)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		_ = os.WriteFile(path, data, 0o600)
	}
}

// savedScans lists the autosaves and the remembered files that can still be
// read, newest first.
func savedScans() []RecentScan {
	var out []RecentScan
	seen := map[string]bool{}
	add := func(path string, autosave bool) {
		if seen[path] {
			return
		}
		seen[path] = true
		if m, err := snapshot.ReadMeta(path); err == nil {
			out = append(out, recentScan(path, &m, autosave))
		}
	}
	if dir, err := autosaveDir(); err == nil {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), snapshot.Ext) {
				add(filepath.Join(dir, e.Name()), true)
			}
		}
	}
	recentMu.Lock()
	files := readRecent()
	recentMu.Unlock()
	for _, f := range files {
		add(f, false)
	}
	slices.SortStableFunc(out, func(a, b RecentScan) int { return cmp.Compare(b.TakenAt, a.TakenAt) })
	return out
}

// RecentScans lists saved scans, newest first: at most limit, and of each
// folder only the newest (the others are offered as baselines).
func (s *DiskService) RecentScans(limit int) []RecentScan {
	out := []RecentScan{}
	for _, r := range savedScans() {
		if len(out) >= limit {
			break
		}
		if !slices.ContainsFunc(out, func(o RecentScan) bool { return sameRoot(o.RootPath, r.RootPath) && o.Host == r.Host }) {
			out = append(out, r)
		}
	}
	return out
}

// Baselines lists the saved scans of the current scan's folder that it can
// be compared with, newest first, without the current scan's own file.
func (s *DiskService) Baselines() []RecentScan {
	sc := s.current()
	if sc == nil {
		return []RecentScan{}
	}
	own := s.ownFile(sc)
	out := []RecentScan{}
	for _, r := range savedScans() {
		if sameRoot(r.RootPath, sc.Tree.RootPath) && r.Path != own && r.TakenAt != takenAt(sc) {
			out = append(out, r)
		}
	}
	return out
}

// ownFile is the file the scan was opened from or autosaved to, or "".
func (s *DiskService) ownFile(sc *scan.Scan) string {
	if o := sc.Origin(); o != nil {
		return o.File
	}
	s.snap.mu.Lock()
	defer s.snap.mu.Unlock()
	return s.snap.autosaved[sc.Generation]
}

// takenAt is when sc was made, in unix milliseconds.
func takenAt(sc *scan.Scan) int64 {
	if o := sc.Origin(); o != nil {
		return o.TakenAt
	}
	return sc.StartedAt().UnixMilli()
}

// finishedScan returns the current scan once all of it was read.
func (s *DiskService) finishedScan() (*scan.Scan, error) {
	sc := s.current()
	switch {
	case sc == nil:
		return nil, errNoScan
	case !idle(sc):
		return nil, errors.New("wait for the scan to finish")
	}
	return sc, nil
}

// suggestedName is the file name offered for saving sc.
func suggestedName(sc *scan.Scan) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return -1
		}
		return r
	}, filepath.Base(sc.Tree.RootPath))
	if name == "" || name == "." {
		name = "scan"
	}
	return name + " " + time.UnixMilli(takenAt(sc)).Format("2006-01-02 15-04") + snapshot.Ext
}

// SaveScan asks where to save the current scan and saves it there. It
// returns the path, or "" if the user cancelled.
func (s *DiskService) SaveScan() (string, error) {
	sc, err := s.finishedScan()
	if err != nil {
		return "", err
	}
	path, err := application.Get().Dialog.SaveFile().
		SetMessage("Save the scan").
		SetFilename(suggestedName(sc)).
		AddFilter("DiskVis scan", "*"+snapshot.Ext).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += snapshot.Ext
	}
	return path, s.SaveScanTo(path)
}

// SaveScanTo saves the current scan to path.
func (s *DiskService) SaveScanTo(path string) error {
	sc, err := s.finishedScan()
	if err != nil {
		return err
	}
	if err := snapshot.WriteFile(context.Background(), path, sc.Tree, snapshot.MetaFor(sc, "DiskVis "+version)); err != nil {
		return err
	}
	addRecent(path)
	return nil
}

// PickSnapshot asks for a snapshot file and returns its path, or "".
func (s *DiskService) PickSnapshot() (string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("Open a saved scan").
		CanChooseFiles(true).
		CanChooseDirectories(false).
		AddFilter("DiskVis scan", "*"+snapshot.Ext).
		AddFilter("diskvis-cli JSON report", "*.json").
		PromptForSingleSelection()
}

// errNoSnapshot is returned for a file that is not a saved scan.
var errNoSnapshot = errors.New("not a DiskVis scan file")

// loadSnapshot reads a saved scan (or a diskvis-cli JSON report).
func loadSnapshot(path string) (*scan.Tree, snapshot.Meta, error) {
	tr, meta, err := snapshot.LoadFile(path)
	if errors.Is(err, snapshot.ErrNotSnapshot) && strings.EqualFold(filepath.Ext(path), ".json") {
		return snapshot.ImportJSONFile(path)
	}
	if errors.Is(err, snapshot.ErrNotSnapshot) {
		return nil, meta, fmt.Errorf("%s: %w", filepath.Base(path), errNoSnapshot)
	}
	return tr, meta, err
}

// OpenScan shows the saved scan at path instead of the current scan. Its
// paths are checked against the disk before any file action, and file
// actions other than copying a path are refused for a scan made on another
// computer.
func (s *DiskService) OpenScan(path string) (ScanInfo, error) {
	s.mu.Lock()
	s.generation++
	gen := s.generation
	s.mu.Unlock()

	tr, meta, err := loadSnapshot(path)
	if err != nil {
		return ScanInfo{}, err
	}
	origin := &scan.Origin{File: path, TakenAt: meta.TakenAt, Host: meta.Host, OS: meta.OS, Remote: !snapshot.IsLocal(meta.Host)}
	sc := scan.Loaded(tr, gen, meta.Progress(), meta.DeniedPaths, origin)

	s.mu.Lock()
	if s.scan != nil && s.scan.Generation > gen {
		s.mu.Unlock()
		return ScanInfo{}, errSuperseded
	}
	old := s.scan
	s.scan = sc
	s.mu.Unlock()
	if old != nil {
		old.Cancel()
	}
	addRecent(path)
	if app := application.Get(); app != nil {
		app.Event.Emit(EventProgress, sc.Progress())
	}
	return ScanInfo{Generation: gen, RootID: tr.Root.ID, RootPath: tr.RootPath, Snapshot: origin}, nil
}

// CompareInfo describes the comparison of the current scan with a baseline.
type CompareInfo struct {
	// Generation is the scan the comparison belongs to.
	Generation int    `json:"generation"`
	File       string `json:"file"`
	RootPath   string `json:"rootPath"`
	Host       string `json:"host"`
	// TakenAt is when the baseline was made, in unix milliseconds.
	TakenAt int64 `json:"takenAt"`
	// SameRoot: the baseline is of the same folder. Comparing others
	// works by relative path (a copy, the same share on another computer).
	SameRoot bool `json:"sameRoot"`
	// Change is the change of the whole scan.
	Change scan.Change `json:"change"`
	// Cancelled: the baseline scan was stopped, so it lacks some items.
	Cancelled bool `json:"cancelled"`
}

// errNoCompare is returned while the current scan is not being compared.
var errNoCompare = errors.New("not comparing")

// Compare compares the current scan with the saved scan at path, by
// default ("") with the newest earlier scan of the same folder.
func (s *DiskService) Compare(path string) (CompareInfo, error) {
	sc, err := s.finishedScan()
	if err != nil {
		return CompareInfo{}, err
	}
	if path == "" {
		list := s.Baselines()
		i := slices.IndexFunc(list, func(r RecentScan) bool { return r.TakenAt < takenAt(sc) })
		if i < 0 {
			return CompareInfo{}, errors.New("there is no earlier scan of this folder to compare with")
		}
		path = list[i].Path
	}
	goos := runtime.GOOS
	if o := sc.Origin(); o != nil {
		goos = o.OS
	}
	m, err := snapshot.ReadMeta(path)
	if err != nil {
		return CompareInfo{}, err
	}
	d, meta, err := snapshot.CompareFile(sc.Tree, path, snapshot.FoldCase(goos) || snapshot.FoldCase(m.OS))
	if err != nil {
		return CompareInfo{}, err
	}
	change, _ := d.Change(sc.Tree.Root.ID)
	info := CompareInfo{
		Generation: sc.Generation, File: path, RootPath: meta.RootPath, Host: meta.Host,
		TakenAt: meta.TakenAt, SameRoot: sameRoot(meta.RootPath, sc.Tree.RootPath),
		Change: change, Cancelled: meta.Cancelled,
	}
	s.snap.mu.Lock()
	defer s.snap.mu.Unlock()
	if cur := s.current(); cur != sc {
		return CompareInfo{}, errStale
	}
	s.snap.diff, s.snap.compare = d, info
	return info, nil
}

// StopCompare ends the comparison.
func (s *DiskService) StopCompare() {
	s.snap.mu.Lock()
	s.snap.diff = nil
	s.snap.mu.Unlock()
}

// diffFor returns the comparison of the current scan.
func (s *DiskService) diffFor() (*scan.Diff, error) {
	sc := s.current()
	s.snap.mu.Lock()
	defer s.snap.mu.Unlock()
	if sc == nil || s.snap.diff == nil || s.snap.compare.Generation != sc.Generation {
		return nil, errNoCompare
	}
	return s.snap.diff, nil
}

// CompareRows is Rows while comparing: every row carries its change, and
// items that are gone are listed with no size. byChange sorts by growth.
func (s *DiskService) CompareRows(expanded []uint32, mode string, byChange bool) ([]scan.Item, error) {
	d, err := s.diffFor()
	if err != nil {
		return nil, err
	}
	set := make(map[uint32]bool, len(expanded))
	for _, id := range expanded {
		set[id] = true
	}
	return d.Rows(set, scan.ParseMode(mode), rowLimit, byChange), nil
}

// Changes returns the changes of the given nodes (for the treemap).
func (s *DiskService) Changes(ids []uint32) ([]scan.Change, error) {
	d, err := s.diffFor()
	if err != nil {
		return nil, err
	}
	return d.Changes(ids), nil
}

// GrewMost lists what grew most below id.
func (s *DiskService) GrewMost(id uint32, limit int, mode string) ([]scan.GrowthItem, error) {
	d, err := s.diffFor()
	if err != nil {
		return nil, err
	}
	return d.GrewMost(id, min(max(limit, 1), 10000), scan.ParseMode(mode)), nil
}

// errRemote refuses file actions on a scan made on another computer.
var errRemote = errors.New("this scan was made on another computer; its paths do not name files here")

// checkLocal refuses file actions other than copying a path for a scan
// made on another computer.
func checkLocal(sc *scan.Scan) error {
	if o := sc.Origin(); o != nil && o.Remote {
		return errRemote
	}
	return nil
}

// takenAtOf is when a scan read from a snapshot was made (unix ms), 0 for a
// live scan.
func takenAtOf(sc *scan.Scan) int64 {
	if o := sc.Origin(); o != nil {
		return o.TakenAt
	}
	return 0
}

// watchDrops forwards files dropped onto the window to the frontend, which
// opens a saved scan or scans a folder.
func watchDrops(w *application.WebviewWindow) {
	w.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		if files := e.Context().DroppedFiles(); len(files) > 0 {
			application.Get().Event.Emit(EventFilesDropped, files)
		}
	})
}

// IsDir reports whether path is a folder (for dropped paths).
func (s *DiskService) IsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// localPath is path for actions on the file itself (reveal, open): refused
// for a scan made on another computer.
func (s *DiskService) localPath(generation int, id uint32) (string, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return "", err
	}
	if err := checkLocal(sc); err != nil {
		return "", err
	}
	return s.path(generation, id)
}

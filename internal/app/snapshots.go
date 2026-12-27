package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"moraina/internal/configdir"
	"moraina/internal/fsutil"
	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/snapshot"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Saved scans ("snapshots"): saving a scan, opening one instead of
// scanning, autosaving every finished scan, and comparing a scan with an
// earlier one (a saved scan, or another open scan of the same folder). The
// file format is internal/snapshot's.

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

// autosaveSubdir is the folder in the config folder that autosaveDir is.
const autosaveSubdir = "scans"

// autosaveDir is where finished scans are saved automatically.
func autosaveDir() (string, error) {
	dir, err := configdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, autosaveSubdir), nil
}

// snapshots is the DiskService's state for saved scans.
type snapshots struct {
	mu sync.Mutex
	// autosaved maps a scan generation to the file it was autosaved to.
	autosaved map[int]string
	// saving counts autosaves in progress (tests wait for them).
	saving sync.WaitGroup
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
		Autosave: autosave, Remote: !looksMadeHere(m, path),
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

// scanFinished is called once when the scan of t stops. A finished live
// scan is autosaved in the background if that is on (never in a server
// build, which writes nothing to the config folder); closing or replacing
// the tab stops that.
func (s *DiskService) scanFinished(t *openScan) {
	sc := t.sc
	if serverMode || sc.Origin() != nil || sc.Progress().Cancelled || !s.store().Get().Snapshots.Autosave {
		return
	}
	s.snap.saving.Go(func() {
		path, err := s.autosave(t.ctx, sc)
		if errors.Is(err, context.Canceled) {
			return // the tab was closed
		}
		if err != nil {
			if app := application.Get(); app != nil {
				app.Logger.Warn("autosave failed", "error", err)
			}
			return
		}
		s.saveSession()
		if app := application.Get(); app != nil {
			app.Event.Emit(EventSnapshots, path)
		}
	})
}

// autosave saves sc to the autosave folder and deletes the oldest autosaves
// of its folder beyond the number to keep.
func (s *DiskService) autosave(ctx context.Context, sc *scan.Scan) (string, error) {
	if serverMode {
		return "", errServerMode
	}
	select {
	case <-sc.Idle():
	case <-ctx.Done():
		return "", ctx.Err()
	}
	dir, err := autosaveDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	key := rootKey(sc.Tree.RootPath)
	path := filepath.Join(dir, key+"-"+sc.StartedAt().Format("20060102-150405.000")+snapshot.Ext)
	if err := snapshot.WriteFile(ctx, path, sc.Tree, snapshot.MetaFor(sc, "Moraina "+version)); err != nil {
		return "", err
	}
	s.snap.mu.Lock()
	if s.snap.autosaved == nil {
		s.snap.autosaved = map[int]string{}
	}
	s.snap.autosaved[sc.Generation] = path
	s.snap.mu.Unlock()
	pruneAutosaves(dir, key, s.store().Get().Snapshots.AutosaveKeep, s.filesInUse())
	return path, nil
}

// filesInUse are the saved scans pruning must not delete: those open tabs
// were opened from or autosaved to, and those the session file lists
// (maybe another Moraina's tabs), all to be reopened.
func (s *DiskService) filesInUse() []string {
	files := s.sessionFiles()
	if path, err := sessionFile(); err == nil {
		sessionMu.Lock()
		files = append(files, readSession(path)...)
		sessionMu.Unlock()
	}
	return files
}

// staleTempAge is how old a temporary file of an unfinished save in the
// autosave folder must be to be deleted: one that young may belong to a
// save in progress in another Moraina (the one starting as administrator).
const staleTempAge = time.Hour

// ServiceStartup tidies the autosave folder when the app starts.
func (s *DiskService) ServiceStartup(context.Context, application.ServiceOptions) error {
	go sweepAutosaveTemps()
	return nil
}

// sweepAutosaveTemps deletes the temporary files saves left in the
// autosave folder when Moraina was killed or crashed while saving.
func sweepAutosaveTemps() {
	if serverMode {
		return // it touches nothing in the config folder
	}
	dir, err := autosaveDir()
	if err != nil {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(dir, ".moraina-*.tmp"))
	for _, m := range matches {
		if fi, err := os.Lstat(m); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > staleTempAge {
			_ = os.Remove(m)
		}
	}
}

// pruneAutosaves keeps the newest keep autosaves whose names start with key,
// and those in inUse.
func pruneAutosaves(dir, key string, keep int, inUse []string) {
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
		path := filepath.Join(dir, n)
		if !slices.ContainsFunc(inUse, func(f string) bool { return sameRoot(f, path) }) {
			_ = os.Remove(path)
		}
	}
}

// recentFile lists the scans the user saved or opened outside the autosave
// folder, newest first.
func recentFile() (string, error) {
	dir, err := configdir.Dir()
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
	if dir, err := autosaveDir(); err == nil && sameRoot(filepath.Dir(file), dir) {
		return
	}
	recentMu.Lock()
	defer recentMu.Unlock()
	path, err := recentFile()
	if err != nil {
		return
	}
	// Another Moraina may add to the list at the same time.
	release := fsutil.Lock(path)
	defer release()
	list := slices.DeleteFunc(readRecent(), func(p string) bool { return sameRoot(p, file) })
	list = append([]string{file}, list...)
	list = list[:min(len(list), maxRecent)]
	data, _ := json.Marshal(list)
	_ = settings.WriteAtomic(path, data) // another instance may be reading it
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

// Baselines lists the saved scans of the folder of the scan of generation
// that it can be compared with, newest first, without the scan's own file.
func (s *DiskService) Baselines(generation int) []RecentScan {
	sc, err := s.scanFor(generation)
	if err != nil {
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

// errUnfinished refuses saving or comparing a scan that still runs.
var errUnfinished = errors.New("wait for the scan to finish")

// finishedScan returns the open scan of generation once all of it was read.
func (s *DiskService) finishedScan(generation int) (*openScan, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return nil, err
	}
	if !idle(t.sc) {
		return nil, errUnfinished
	}
	return t, nil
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

// SaveScan asks where to save the scan of generation and saves it there.
// It returns the path, or "" if the user cancelled.
func (s *DiskService) SaveScan(generation int) (string, error) {
	if serverMode {
		return "", errServerMode
	}
	t, err := s.finishedScan(generation)
	if err != nil {
		return "", err
	}
	sc := t.sc
	path, err := application.Get().Dialog.SaveFile().
		SetMessage("Save the scan").
		SetFilename(suggestedName(sc)).
		AddFilter("Moraina scan", "*"+snapshot.Ext).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += snapshot.Ext
	}
	return path, s.saveScanTo(generation, path)
}

// saveScanTo saves the scan of generation to path. Not bound: the
// frontend saves through SaveScan, whose path the user picked, so that
// script in the window cannot write files where it likes.
func (s *DiskService) saveScanTo(generation int, path string) error {
	t, err := s.finishedScan(generation)
	if err != nil {
		return err
	}
	sc := t.sc
	if err := snapshot.SaveFile(context.Background(), path, sc.Tree, snapshot.MetaFor(sc, "Moraina "+version)); err != nil {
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
		AddFilter("Moraina scan", "*"+snapshot.Ext).
		AddFilter("moraina-cli JSON report", "*.json").
		PromptForSingleSelection()
}

// errNoSnapshot is returned for a file that is not a saved scan.
var errNoSnapshot = errors.New("not a Moraina scan file")

// loadSnapshot reads a saved scan (or a moraina-cli JSON report).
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

// OpenScan opens the saved scan at path: in a new tab (replace 0) or
// instead of the scan of generation replace. Its paths are checked against
// the disk before any file action, and file actions other than copying a
// path are refused for a scan made on another computer.
func (s *DiskService) OpenScan(path string, replace int) (ScanInfo, error) {
	if err := s.canOpen(replace); err != nil {
		return ScanInfo{}, err
	}
	gen := s.nextGeneration()

	tr, meta, err := loadSnapshot(path)
	if err != nil {
		return ScanInfo{}, err
	}
	// Its cleanup tags follow the rules as set now (disabled ones, the
	// user's), and it hides hidden items if the settings say so.
	tr.Retag(s.ruleSet(true).Matcher, meta.Rules)
	tr.SetShowHidden(s.store().Get().Display.ShowHidden)
	origin := originOf(path, &meta)
	origin.LinksUnknown = meta.Minor < 2 && tr.MayHideLinks()
	sc := scan.Loaded(tr, gen, meta.Progress(), meta.DeniedPaths, origin)
	if _, err := s.install(sc, replace); err != nil {
		return ScanInfo{}, err
	}
	addRecent(path)
	if app := application.Get(); app != nil {
		app.Event.Emit(EventProgress, sc.Progress())
	}
	return ScanInfo{Generation: gen, RootID: tr.Root.ID, RootPath: tr.RootPath, Snapshot: origin}, nil
}

// CompareInfo describes the comparison of a scan with a baseline.
type CompareInfo struct {
	// Generation is the scan the comparison belongs to.
	Generation int `json:"generation"`
	// File is the saved scan compared with, "" for an open scan.
	File string `json:"file"`
	// Baseline is the generation of the open scan compared with, 0 for a
	// saved scan.
	Baseline int    `json:"baseline,omitempty"`
	RootPath string `json:"rootPath"`
	Host     string `json:"host"`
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

// errNoCompare is returned while a scan is not being compared.
var errNoCompare = errors.New("not comparing")

// Compare compares the scan of generation with the saved scan at path, by
// default ("") with the newest earlier scan of the same folder.
func (s *DiskService) Compare(generation int, path string) (CompareInfo, error) {
	t, err := s.finishedScan(generation)
	if err != nil {
		return CompareInfo{}, err
	}
	sc := t.sc
	if path == "" {
		list := s.Baselines(generation)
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
	return info, t.setDiff(d, info)
}

// setDiff makes d the comparison of t, unless t was closed meanwhile.
func (t *openScan) setDiff(d *scan.Diff, info CompareInfo) error {
	t.cmp.mu.Lock()
	defer t.cmp.mu.Unlock()
	if t.closed() {
		return errClosed
	}
	t.cmp.diff, t.cmp.info = d, info
	return nil
}

// errStopExport ends a tree's Export early.
var errStopExport = errors.New("stopped")

// CompareWithScan compares the scan of generation with another open scan
// (another tab), usually an earlier scan of the same folder. Both must be
// finished.
func (s *DiskService) CompareWithScan(generation, baseline int) (CompareInfo, error) {
	if generation == baseline {
		return CompareInfo{}, errors.New("a scan cannot be compared with itself")
	}
	t, err := s.finishedScan(generation)
	if err != nil {
		return CompareInfo{}, err
	}
	b, err := s.finishedScan(baseline)
	if err != nil {
		return CompareInfo{}, fmt.Errorf("the scan to compare with: %w", err)
	}
	sc, base := t.sc, b.sc
	goos, baseOS, host := runtime.GOOS, runtime.GOOS, snapshot.Hostname()
	if o := sc.Origin(); o != nil {
		goos = o.OS
	}
	if o := base.Origin(); o != nil {
		baseOS, host = o.OS, o.Host
	}
	// The baseline's records come straight from its tree, in the order a
	// saved scan holds them (Export lets writers in now and then); writers
	// to the compared tree wait until NewDiff is done. One such comparison
	// at a time.
	s.crossCompare.Lock()
	defer s.crossCompare.Unlock()
	next, stop := iter.Pull(func(yield func(scan.Record) bool) {
		_ = base.Tree.Export(b.ctx, func(rec *scan.Record) error {
			if !yield(*rec) {
				return errStopExport
			}
			return nil
		})
	})
	defer stop()
	d, err := scan.NewDiff(sc.Tree, snapshot.FoldCase(goos) || snapshot.FoldCase(baseOS), func(rec *scan.Record) error {
		r, ok := next()
		if !ok {
			if b.closed() {
				return errClosed
			}
			return fmt.Errorf("%w: the scan to compare with ended early", scan.ErrCorrupt)
		}
		*rec = r
		return nil
	})
	if err != nil {
		return CompareInfo{}, err
	}
	change, _ := d.Change(sc.Tree.Root.ID)
	info := CompareInfo{
		Generation: sc.Generation, Baseline: base.Generation, RootPath: base.Tree.RootPath, Host: host,
		TakenAt: takenAt(base), SameRoot: sameRoot(base.Tree.RootPath, sc.Tree.RootPath),
		Change: change, Cancelled: base.Progress().Cancelled,
	}
	return info, t.setDiff(d, info)
}

// StopCompare ends the comparison of the scan of generation.
func (s *DiskService) StopCompare(generation int) {
	t, err := s.tabFor(generation)
	if err != nil {
		return
	}
	t.cmp.mu.Lock()
	t.cmp.diff = nil
	t.cmp.mu.Unlock()
}

// diff returns the comparison of t.
func (t *openScan) diff() (*scan.Diff, error) {
	t.cmp.mu.Lock()
	defer t.cmp.mu.Unlock()
	if t.cmp.diff == nil {
		return nil, errNoCompare
	}
	return t.cmp.diff, nil
}

// diffFor returns the comparison of the scan of generation.
func (s *DiskService) diffFor(generation int) (*scan.Diff, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return nil, err
	}
	return t.diff()
}

// CompareRows is Rows while comparing: every row carries its change, and
// items that are gone are listed with no size. byChange sorts by growth.
func (s *DiskService) CompareRows(generation int, expanded []uint32, mode string, byChange bool) ([]scan.Item, error) {
	d, err := s.diffFor(generation)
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
func (s *DiskService) Changes(generation int, ids []uint32) ([]scan.Change, error) {
	d, err := s.diffFor(generation)
	if err != nil {
		return nil, err
	}
	return d.Changes(ids), nil
}

// GrewMost lists what grew most below id.
func (s *DiskService) GrewMost(generation int, id uint32, limit int, mode string) ([]scan.GrowthItem, error) {
	d, err := s.diffFor(generation)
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
	return sc.Tree.LocalPath(id)
}

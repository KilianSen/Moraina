package main

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"diskvis/internal/diskmap"
	"diskvis/internal/drive"
	"diskvis/internal/elevate"
	"diskvis/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The disk map: where the files of a scan lie on their volume, how
// fragmented they are, and what the platform's own tools advise
// (internal/diskmap). DiskVis only reads here; it never moves data.
//
// AnalyzeDiskMap reads the extents of every file of the scan (from the NTFS
// master file table when run as administrator, else file by file) and
// keeps the map with the scan; the other calls draw it at the size the view needs
// and answer questions about it (which files are in a cell, where a
// folder's files are).

// EventDiskMap is emitted several times a second while AnalyzeDiskMap
// runs, and once more when it ends.
const EventDiskMap = "diskmap:progress"

func init() {
	application.RegisterEvent[DiskMapProgress](EventDiskMap)
}

// DiskMapProgress tells how far AnalyzeDiskMap is.
type DiskMapProgress struct {
	Generation int              `json:"generation"`
	Progress   diskmap.Progress `json:"progress"`
}

// DiskMapStatus describes the volume of a scan, its drive, the analysis if
// one was made, and the advice.
type DiskMapStatus struct {
	Generation int `json:"generation"`
	// Volume is the drive or mount point the scan is on, FS its
	// filesystem.
	Volume  string `json:"volume"`
	FS      string `json:"fs"`
	Network bool   `json:"network"`
	// Supported is false where no map can be drawn (macOS, network
	// drives, filesystems that do not tell); Reason then says why.
	Supported bool       `json:"supported"`
	Reason    string     `json:"reason"`
	Drive     drive.Info `json:"drive"`
	// DriveError says why nothing is known about the drive, if so.
	DriveError string `json:"driveError"`
	// Elevated: running as administrator or root. On Windows, without it
	// the map cannot tell free space from other files' space.
	Elevated bool `json:"elevated"`
	Running  bool `json:"running"`
	// Stale is set when the tree changed since the analysis (live
	// refresh, items moved to the trash): the map shows the files as they
	// were then.
	Stale bool `json:"stale"`
	// Summary is the analysis, nil before AnalyzeDiskMap.
	Summary *diskmap.Summary `json:"summary"`
	Advice  []diskmap.Advice `json:"advice"`
}

// DiskMapCells is the map drawn in Count cells (fewer than asked for on a
// small volume), each a diskmap.Class.
type DiskMapCells struct {
	Cells []byte `json:"cells"`
	Count int    `json:"count"`
	// BytesPerCell is how much of the volume one cell stands for, on
	// average: cell i covers the fine buckets i*Buckets/Count up to
	// (i+1)*Buckets/Count (integer division), each BucketBytes wide, the
	// last ending at Total.
	BytesPerCell float64 `json:"bytesPerCell"`
	Buckets      int     `json:"buckets"`
	BucketBytes  int64   `json:"bucketBytes"`
	Total        int64   `json:"total"`
}

// DiskMapCell is what lies in one cell.
type DiskMapCell struct {
	From  int64              `json:"from"`
	To    int64              `json:"to"`
	Files []diskmap.CellFile `json:"files"`
	// Total is how many files have data in the cell; Files lists the
	// largest shares.
	Total int `json:"total"`
}

// diskMapState is an open scan's disk map.
type diskMapState struct {
	mu      sync.Mutex
	seq     uint64
	cancel  context.CancelFunc
	m       *diskmap.Map
	tree    treeState // the tree m was made from
	reason  string    // why the last analysis could not map the volume
	running bool

	// The volume and drive of the scan, looked up once: the view asks
	// for the status every few seconds while an analysis runs.
	factsOnce sync.Once
	facts     volumeFacts
}

// volumeFacts is what is known about the volume and drive of a scan.
type volumeFacts struct {
	vol      volumes.Volume
	found    bool
	drive    drive.Info
	driveErr string
}

// driveTimeout bounds asking about the drive (an unresponsive USB disk,
// a hung device): the status answers without it after that. A variable
// for the tests.
var driveTimeout = 5 * time.Second

// driveOf and listVolumes are drive.Of and volumes.List; tests replace
// them.
var (
	driveOf     = drive.Of
	listVolumes = volumes.List
)

// factsOf looks up the volume and drive of root, once per scan.
func (d *diskMapState) factsOf(root string) volumeFacts {
	d.factsOnce.Do(func() {
		f := volumeFacts{}
		f.vol, f.found = volumeOf(root)
		if f.found && f.vol.Network {
			// The server's disks are not this computer's to ask about.
			f.drive, f.driveErr = drive.Info{Kind: drive.KindUnknown}, "This is a network drive."
		} else {
			info, err := driveWithin(root, driveTimeout)
			f.drive = info
			if err != nil {
				f.driveErr = err.Error()
			}
		}
		d.facts = f
	})
	return d.facts
}

// driveWithin asks driveOf, giving up after timeout (the call is left to
// finish in the background).
func driveWithin(path string, timeout time.Duration) (drive.Info, error) {
	type result struct {
		info drive.Info
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		info, err := driveOf(path)
		ch <- result{info, err}
	}()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.info, r.err
	case <-t.C:
		return drive.Info{Kind: drive.KindUnknown}, errDriveTimeout
	}
}

var errDriveTimeout = errors.New("the drive did not answer in time")

var (
	errMapScanning = errors.New("wait for the scan to finish before mapping the disk")
	errNoMap       = errors.New("the disk was not analyzed yet")
)

// cellFilesLimit caps the files DiskMapCell lists.
const cellFilesLimit = 200

// DiskMapStatus returns what is known about the volume of the scan, and the
// analysis if one was made.
func (s *DiskService) DiskMapStatus(generation int) (DiskMapStatus, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return DiskMapStatus{}, err
	}
	return diskMapStatus(t), nil
}

func diskMapStatus(t *openScan) DiskMapStatus {
	root := t.sc.Tree.RootPath
	st := DiskMapStatus{Generation: t.sc.Generation, Supported: true, Elevated: elevate.IsElevated()}
	d := &t.dmap
	facts := d.factsOf(root)
	if facts.found {
		st.Volume, st.FS, st.Network = facts.vol.Path, facts.vol.FS, facts.vol.Network
	}
	st.Drive, st.DriveError = facts.drive, facts.driveErr
	if st.Drive.Kind == "" {
		st.Drive.Kind = drive.KindUnknown
	}
	switch {
	case runtime.GOOS == "darwin":
		st.Supported = false
		st.Reason = "macOS does not tell programs where a file's data is on disk. APFS is copy on write and nearly always on an SSD, where the physical layout means little anyway."
	case st.Network:
		st.Supported = false
		st.Reason = "This is a network drive: the server does not tell where files are on its disks."
	case checkLocal(t.sc) != nil:
		st.Supported = false
		st.Reason = "This scan was made on another computer."
	}

	d.mu.Lock()
	m, reason, running, made := d.m, d.reason, d.running, d.tree
	d.mu.Unlock()
	st.Running = running
	st.Stale = m != nil && stateOf(t.sc) != made
	if reason != "" {
		st.Supported, st.Reason = false, reason
	}
	var sum *diskmap.Summary
	if m != nil {
		s := m.Summary()
		sum = &s
		if st.FS == "" {
			st.FS = s.FS
		}
		if st.Volume == "" {
			st.Volume = s.Root
		}
	}
	st.Summary = sum
	st.Advice = diskmap.Advise(diskmap.AdviceInput{
		OS: runtime.GOOS, FS: st.FS, Mount: st.Volume, Network: st.Network,
		Drive: st.Drive, Summary: sum,
	})
	return st
}

// volumeOf returns the listed volume path is on: the one with the longest
// path that contains it.
func volumeOf(path string) (volumes.Volume, bool) {
	var best volumes.Volume
	found := false
	for _, v := range listVolumes() {
		if within(path, v.Path) && (!found || len(v.Path) > len(best.Path)) {
			best, found = v, true
		}
	}
	return best, found
}

// within reports whether path is root or below it.
func within(path, root string) bool {
	if runtime.GOOS == "windows" {
		path, root = strings.ToLower(path), strings.ToLower(root)
	}
	if path == root || root == "/" {
		return true
	}
	root = strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	return strings.HasPrefix(path+string(filepath.Separator), root)
}

// AnalyzeDiskMap reads where the files of the scan are on the volume and
// keeps the map, emitting EventDiskMap as it goes. An analysis of the same
// scan still running is stopped first. Stopped by CancelDiskMap, it keeps
// what was read so far. Closing the scan stops it too.
func (s *DiskService) AnalyzeDiskMap(ctx context.Context, generation int) (DiskMapStatus, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return DiskMapStatus{}, err
	}
	sc := t.sc
	if err := checkLocal(sc); err != nil {
		return DiskMapStatus{}, err
	}
	if !idle(sc) {
		return DiskMapStatus{}, errMapScanning
	}

	d := &t.dmap
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.mu.Lock()
	if d.cancel != nil {
		d.cancel()
	}
	d.seq++
	my := d.seq
	d.cancel = cancel
	d.running = true
	d.mu.Unlock()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()

	// The tree as it is now, before its files are listed: a change after
	// this makes the map stale.
	made := stateOf(sc)
	src := sc.Tree.MapFiles(sc.Tree.Root.ID)
	files := make([]diskmap.File, len(src))
	for i, f := range src {
		files[i] = diskmap.File{ID: f.ID, Name: f.Name, Alloc: f.Alloc, NoData: f.NoData}
	}
	app := application.Get()
	m, err := diskmap.Analyze(ctx, diskmap.Input{
		Root:     sc.Tree.RootPath,
		Files:    files,
		PathOf:   sc.Tree.Path,
		Parent:   sc.Tree.Parent,
		RootID:   sc.Tree.Root.ID,
		Interval: 250 * time.Millisecond,
		Progress: func(p diskmap.Progress) {
			if app != nil {
				app.Event.Emit(EventDiskMap, DiskMapProgress{Generation: generation, Progress: p})
			}
		},
	})

	d.mu.Lock()
	if d.seq == my {
		d.running = false
		d.cancel = nil
		switch {
		case t.closed():
			// Closed meanwhile: closeScan let go of the map; keep it so.
			d.m = nil
		case err == nil:
			d.m, d.reason, d.tree = m, "", made
		case errors.Is(err, diskmap.ErrUnsupported):
			d.m, d.reason = nil, unsupportedReason(err)
		}
	}
	d.mu.Unlock()
	if err != nil && app != nil {
		// Analyze reports "done" only when it built a map: tell views that
		// wait for the end anyway.
		app.Event.Emit(EventDiskMap, DiskMapProgress{Generation: generation, Progress: diskmap.Progress{Phase: "done"}})
	}
	if err != nil && !errors.Is(err, diskmap.ErrUnsupported) {
		return DiskMapStatus{}, err
	}
	return diskMapStatus(t), nil
}

// unsupportedReason turns "the disk map is not available: X" into "X".
func unsupportedReason(err error) string {
	msg := err.Error()
	if _, after, ok := strings.Cut(msg, diskmap.ErrUnsupported.Error()+": "); ok {
		msg = after
	}
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
		if !strings.HasSuffix(msg, ".") {
			msg += "."
		}
	}
	return msg
}

// CancelDiskMap stops the analysis of the scan, if one runs.
func (s *DiskService) CancelDiskMap(generation int) {
	t, err := s.tabFor(generation)
	if err != nil {
		return
	}
	t.dmap.mu.Lock()
	if t.dmap.cancel != nil {
		t.dmap.cancel()
	}
	t.dmap.mu.Unlock()
}

func (s *DiskService) diskMap(generation int) (*openScan, *diskmap.Map, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return nil, nil, err
	}
	t.dmap.mu.Lock()
	m := t.dmap.m
	t.dmap.mu.Unlock()
	if m == nil {
		return nil, nil, errNoMap
	}
	return t, m, nil
}

// DiskMapCells draws the map in at most cells cells.
func (s *DiskService) DiskMapCells(generation, cells int) (DiskMapCells, error) {
	_, m, err := s.diskMap(generation)
	if err != nil {
		return DiskMapCells{}, err
	}
	c := m.Cells(cells)
	buckets, bucket := m.Buckets()
	total := m.Summary().Total
	return DiskMapCells{
		Cells: c, Count: len(c), BytesPerCell: float64(total) / float64(len(c)),
		Buckets: buckets, BucketBytes: bucket, Total: total,
	}, nil
}

// DiskMapCell lists the files with data in cell of cells, the most bytes in
// the cell first.
func (s *DiskService) DiskMapCell(generation, cell, cells int) (DiskMapCell, error) {
	t, m, err := s.diskMap(generation)
	if err != nil {
		return DiskMapCell{}, err
	}
	n := m.CellCount(cells)
	if cell < 0 || cell >= n {
		return DiskMapCell{}, errors.New("no such cell")
	}
	from, to := m.CellBytes(cell, n)
	files, total := m.CellFiles(cell, n, cellFilesLimit, inTree(t))
	return DiskMapCell{From: from, To: to, Files: files, Total: total}, nil
}

// inTree keeps the mapped files still in the tree: not moved to the trash
// or deleted (live refresh) since the analysis. Files without a node
// (NTFS metafiles) stay.
func inTree(t *openScan) func(id uint32) bool {
	return func(id uint32) bool { return id == diskmap.NoNode || t.sc.Tree.Exists(id) }
}

// DiskMapHighlight returns, per cell, 1 where the data of the given nodes
// (files, or all files below folders) lies.
func (s *DiskService) DiskMapHighlight(generation int, ids []uint32, cells int) ([]byte, error) {
	t, m, err := s.diskMap(generation)
	if err != nil {
		return nil, err
	}
	var files []uint32
	for _, id := range ids {
		files = append(files, t.sc.Tree.FileIDs(id)...)
	}
	return m.Highlight(files, cells), nil
}

// DiskMapFragmented returns the files in the most pieces, at most limit.
func (s *DiskService) DiskMapFragmented(generation, limit int) ([]diskmap.FileFrags, error) {
	t, m, err := s.diskMap(generation)
	if err != nil {
		return nil, err
	}
	return m.MostFragmented(min(max(limit, 1), 1000), inTree(t)), nil
}

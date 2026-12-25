package main

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"moraina/internal/scan"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Insights: the cleanup heuristics beyond fixed rules (internal/scan's
// insights.go), worked out once a scan is finished and kept per scan
// generation until something that changes them changes.
//
// Working them out takes seconds of CPU for a few million files, and live
// refresh changes a busy drive every second or two. So after the tree
// changed, the last result is served marked Stale (findings with items
// that are gone left out) and worked out again in the background at most every
// insightsMaxAge, or sooner when the totals moved by more than
// insightsMoved; EventInsights tells when the new one is ready.
// RefreshInsights works them out at once.

// EventInsights is emitted with the generation when insights worked out in
// the background are ready.
const EventInsights = "scan:insights"

func init() {
	application.RegisterEvent[int](EventInsights)
}

const (
	// insightsMaxAge is how long a stale result is served at most before
	// it is worked out again.
	insightsMaxAge = time.Minute
	// insightsMoved is the share of the root's totals by which the tree
	// must change for the insights to be worked out again at once.
	insightsMoved = 0.01
)

// InsightsInfo is what the Cleanup tab shows below the rule matches.
type InsightsInfo struct {
	// Pending is set while the scan runs: insights are worked out from
	// the finished tree only.
	Pending bool `json:"pending"`
	// Stale is set when the tree changed since Result was worked out
	// (live refresh, moving items to the trash); a new result follows.
	Stale  bool                `json:"stale,omitempty"`
	Result *scan.InsightResult `json:"result,omitempty"`
	// LinksUnknown: the scan was saved by an older version that did not
	// flag further hard links (scan.Origin.LinksUnknown), so copies made
	// of hard links may be reported as reclaimable.
	LinksUnknown bool `json:"linksUnknown,omitempty"`
}

// treeState is what of the tree's content the insights were worked out
// from: its content version (live refresh) and the root's totals (which
// Remove changes).
type treeState struct {
	version            uint64
	size, alloc, files int64
}

func stateOf(sc *scan.Scan) treeState {
	root, _ := sc.Tree.Node(sc.Tree.Root.ID)
	return treeState{version: sc.Version(), size: root.Size, alloc: root.Alloc, files: root.Files}
}

// moved reports whether the sizes of b differ from a's by more than
// insightsMoved. (The number of files is left out: in a small tree one
// file more is a large share.)
func (a treeState) moved(b treeState) bool {
	far := func(x, y int64) bool {
		d := float64(x - y)
		return d*d > insightsMoved*insightsMoved*float64(max(x, y, 1))*float64(max(x, y, 1))
	}
	return far(a.size, b.size) || far(a.alloc, b.alloc)
}

// insightCache keeps the last insights worked out for an open scan.
type insightCache struct {
	mu sync.Mutex // held while working out in the foreground
	// key holds the inputs other than the tree's content.
	key    string
	result *scan.InsightResult
	state  treeState // the tree the result was worked out from
	at     time.Time // when it was
	// running is set while a background run works them out again.
	running bool
	// now replaces time.Now in tests.
	now func() time.Time
}

func (c *insightCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Insights returns the insights for the subtree of id; mode is "size" or
// "alloc". While the scan runs it only says they are pending.
func (s *DiskService) Insights(generation int, id uint32, mode string) (InsightsInfo, error) {
	return s.insights(generation, id, mode, false)
}

// RefreshInsights is Insights, worked out again now if the tree changed.
func (s *DiskService) RefreshInsights(generation int, id uint32, mode string) (InsightsInfo, error) {
	return s.insights(generation, id, mode, true)
}

func (s *DiskService) insights(generation int, id uint32, mode string, force bool) (InsightsInfo, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return InsightsInfo{}, err
	}
	sc := t.sc
	if !idle(sc) {
		return InsightsInfo{Pending: true}, nil
	}
	m := scan.ParseMode(mode)
	cleanup := s.store().Get().Cleanup
	opts := s.cleanupOptions(sc)
	key := fmt.Sprintf("%d|%d|%s|%v|%d|%s", sc.Generation, id, mode, sc.Tree.ShowsHidden(),
		cleanup.StaleMonths, strings.Join(slices.Sorted(slices.Values(cleanup.Ignored)), "\n"))
	work := func() *scan.InsightResult {
		return sc.Tree.Insights(id, m, time.Now(), scan.InsightOptions{
			Skip:       opts.Skip,
			StaleAfter: opts.StaleAfter,
			Windows:    runtime.GOOS == "windows",
		})
	}

	c := &t.insights
	c.mu.Lock()
	defer c.mu.Unlock()
	st := stateOf(sc)
	oldLinks := sc.Origin() != nil && sc.Origin().LinksUnknown
	if c.result != nil && c.key == key && c.state == st {
		return InsightsInfo{Result: withGrowth(t, c.result, m), LinksUnknown: oldLinks}, nil
	}
	if c.result != nil && c.key == key && !force {
		if !c.running && (c.clock().Sub(c.at) >= insightsMaxAge || c.state.moved(st)) {
			c.running = true
			go s.insightsAgain(t, key, work)
		}
		return InsightsInfo{Stale: true, Result: withGrowth(t, present(sc, c.result), m), LinksUnknown: oldLinks}, nil
	}
	res := work()
	if res == nil {
		return InsightsInfo{}, scan.ErrUnknownNode
	}
	c.key, c.result, c.state, c.at = key, res, st, c.clock()
	return InsightsInfo{Result: withGrowth(t, res, m), LinksUnknown: oldLinks}, nil
}

// insightsAgain works out stale insights in the background and announces
// them.
func (s *DiskService) insightsAgain(t *openScan, key string, work func() *scan.InsightResult) {
	st := stateOf(t.sc)
	res := work()
	c := &t.insights
	c.mu.Lock()
	c.running = false
	ok := res != nil && c.key == key && !t.closed()
	if ok {
		c.result, c.state, c.at = res, st, c.clock()
	}
	c.mu.Unlock()
	if app := application.Get(); ok && app != nil {
		app.Event.Emit(EventInsights, t.sc.Generation)
	}
}

// present returns res without the findings that have items no longer in
// the tree (removed by live refresh or moved to the trash), so that a
// stale result offers nothing that is gone. res is not changed.
func present(sc *scan.Scan, res *scan.InsightResult) *scan.InsightResult {
	gone := func(it scan.InsightItem) bool { return sc.Tree.Get(it.ID) == nil }
	out := *res
	out.Groups = make([]scan.InsightGroup, 0, len(res.Groups))
	for _, g := range res.Groups {
		n := len(g.Findings)
		g.Findings = slices.DeleteFunc(slices.Clone(g.Findings), func(f scan.Insight) bool {
			return slices.ContainsFunc(f.Items, gone)
		})
		if n == 0 || len(g.Findings) > 0 {
			out.Groups = append(out.Groups, g)
		}
	}
	return &out
}

// withGrowth adds to the large logs how much they grew since the scan t is
// compared with, if it is. The cached result is not changed.
func withGrowth(t *openScan, res *scan.InsightResult, m scan.Mode) *scan.InsightResult {
	d, err := t.diff()
	if err != nil {
		return res
	}
	out := *res
	out.Groups = slices.Clone(res.Groups)
	for gi := range out.Groups {
		g := &out.Groups[gi]
		if g.Kind != scan.InsightLogs {
			continue
		}
		g.Findings = slices.Clone(g.Findings)
		for fi := range g.Findings {
			f := &g.Findings[fi]
			f.Items = slices.Clone(f.Items)
			for ii := range f.Items {
				it := &f.Items[ii]
				if ch, ok := d.Change(it.ID); ok {
					grew := ch.Size
					if m == scan.ModeAlloc {
						grew = ch.Alloc
					}
					it.Growth = &grew
				}
			}
		}
	}
	return &out
}

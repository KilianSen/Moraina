package main

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"diskvis/internal/scan"
)

// Insights: the cleanup heuristics beyond fixed rules (internal/scan's
// insights.go), worked out once a scan is finished and kept per scan
// generation until something that changes them changes.

// InsightsInfo is what the Cleanup tab shows below the rule matches.
type InsightsInfo struct {
	// Pending is set while the scan runs: insights are worked out from
	// the finished tree only.
	Pending bool                `json:"pending"`
	Result  *scan.InsightResult `json:"result,omitempty"`
}

// insightCache keeps the last insights worked out for an open scan.
type insightCache struct {
	mu     sync.Mutex // held while working out, so that two calls do it once
	key    string
	result *scan.InsightResult
}

// Insights returns the insights for the subtree of id; mode is "size" or
// "alloc". While the scan runs it only says they are pending.
func (s *DiskService) Insights(generation int, id uint32, mode string) (InsightsInfo, error) {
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
	root, _ := sc.Tree.Node(sc.Tree.Root.ID)
	// Moving items to the trash changes the root's totals, so they are
	// part of the key, with everything else the result depends on.
	key := fmt.Sprintf("%d|%d|%s|%v|%d|%d|%d|%d|%s", sc.Generation, id, mode, sc.Tree.ShowsHidden(),
		cleanup.StaleMonths, root.Size, root.Alloc, root.Files, strings.Join(slices.Sorted(slices.Values(cleanup.Ignored)), "\n"))

	c := &t.insights
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key != key || c.result == nil {
		res := sc.Tree.Insights(id, m, time.Now(), scan.InsightOptions{
			Skip:       opts.Skip,
			StaleAfter: opts.StaleAfter,
			Windows:    runtime.GOOS == "windows",
		})
		if res == nil {
			return InsightsInfo{}, scan.ErrUnknownNode
		}
		c.key, c.result = key, res
	}
	return InsightsInfo{Result: withGrowth(t, c.result, m)}, nil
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

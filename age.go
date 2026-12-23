package main

import (
	"time"

	"diskvis/internal/scan"
)

// Age measures the files under id by modification time and lists the
// largest folders under it untouched for the Cleanup tab's staleness
// threshold (see scan.Tree.Age).
func (s *DiskService) Age(id uint32, mode string) (scan.AgeReport, error) {
	sc := s.current()
	if sc == nil {
		return scan.AgeReport{}, errNoScan
	}
	stale := time.Duration(s.store().Get().Cleanup.StaleMonths) * 30 * 24 * time.Hour
	return sc.Tree.Age(id, scan.ParseMode(mode), time.Now(), scan.AgeOptions{StaleAfter: stale}), nil
}

// TreemapAges is Treemap with each tile's modification time, for coloring
// the treemap by age.
func (s *DiskService) TreemapAges(id uint32, mode string) (*scan.TMNode, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	return sc.Tree.TreemapAges(id, scan.ParseMode(mode)), nil
}

// TypeGroups lists the extension groups of the search's type: filter
// (video, image, …), which the treemap also colors files by.
func (s *DiskService) TypeGroups() map[string][]string {
	return scan.TypeGroups()
}

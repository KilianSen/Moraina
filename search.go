package main

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"

	"diskvis/internal/scan"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// searches cancels an open scan's running search when the next one starts:
// a search box sends one per keystroke, and only the newest answer matters.
type searches struct {
	mu     sync.Mutex
	seq    uint64
	cancel context.CancelFunc
}

func (s *searches) start(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.seq++
	my := s.seq
	s.cancel = cancel
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		if s.seq == my {
			s.cancel = nil
		}
		s.mu.Unlock()
	}
}

// Search finds the nodes of the given scan generation that match the
// query. A search of the same scan still running when the next one starts
// is cancelled and fails with "context canceled"; so is one whose scan is
// closed. Searches of different scans (tabs) do not cancel each other.
func (s *DiskService) Search(ctx context.Context, generation int, req scan.SearchRequest) (scan.SearchResult, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return scan.SearchResult{}, err
	}
	ctx, done := t.search.start(ctx)
	defer done()
	stop := context.AfterFunc(t.ctx, done)
	defer stop()
	return t.sc.Tree.Search(ctx, req, time.Now())
}

// Selection sums up the selected nodes, counting a node inside another
// selected one once.
func (s *DiskService) Selection(generation int, ids []uint32) (scan.SelectionInfo, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return scan.SelectionInfo{}, err
	}
	return sc.Tree.Summarize(ids), nil
}

// CopyPaths puts the nodes' absolute paths on the clipboard, one per line.
func (s *DiskService) CopyPaths(generation int, ids []uint32) error {
	sc, err := s.scanFor(generation)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(ids))
	for _, id := range ids {
		p := sc.Tree.Path(id)
		if p == "" {
			return scan.ErrUnknownNode
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return errors.New("nothing to copy")
	}
	nl := "\n"
	if runtime.GOOS == "windows" {
		nl = "\r\n"
	}
	if !application.Get().Clipboard.SetText(strings.Join(paths, nl)) {
		return errors.New("could not copy to the clipboard")
	}
	return nil
}

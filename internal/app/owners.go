package app

import (
	"context"
	"maps"
	"sync"

	"moraina/internal/owner"
)

// maxOwners caps one Owners call: it is meant for the rows on screen.
const maxOwners = 256

// ownerWorkers is how many owners are read at once: on a network share
// each read is a round trip.
const ownerWorkers = 8

// ownerOf reads a file's owner (a variable for the tests).
var ownerOf = owner.Of

// Owners returns who owns each of the nodes ids of the given scan, by ID:
// "DOMAIN\account" on Windows, the user name elsewhere. The owner is read
// from the file now, one call per node, so the tree asks only for the rows
// it shows (and at most maxOwners at a time). Nodes whose owner cannot be
// read are left out, and so is everything of a scan made on another
// computer.
//
// It returns as soon as ctx is cancelled, with the owners read so far, even
// while reads hang (an unreachable share): those finish in the background
// into a map nobody reads any more.
func (s *DiskService) Owners(ctx context.Context, generation int, ids []uint32) (map[uint32]string, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	if sc.Origin() != nil && sc.Origin().Remote {
		return map[uint32]string{}, nil // its paths name no files here
	}
	ids = ids[:min(len(ids), maxOwners)]
	var mu sync.Mutex
	found := map[uint32]string{}
	var wg sync.WaitGroup
	next := make(chan uint32)
	for range min(ownerWorkers, len(ids)) {
		wg.Go(func() {
			for id := range next {
				path, err := sc.Tree.LocalPath(id)
				if err != nil {
					continue
				}
				if name, err := ownerOf(path); err == nil {
					mu.Lock()
					found[id] = name
					mu.Unlock()
				}
			}
		})
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
feed:
	for _, id := range ids {
		select {
		case next <- id:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	select {
	case <-done:
	case <-ctx.Done():
	}
	mu.Lock()
	defer mu.Unlock()
	return maps.Clone(found), ctx.Err()
}

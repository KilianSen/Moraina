package main

import (
	"context"
	"testing"
)

func TestSearchesCancelThePrevious(t *testing.T) {
	var s searches
	first, doneFirst := s.start(context.Background())
	second, doneSecond := s.start(context.Background())
	if first.Err() == nil {
		t.Error("the first search was not cancelled by the second")
	}
	if second.Err() != nil {
		t.Error("the second search was cancelled")
	}
	// The first one finishing late must not forget the second.
	doneFirst()
	third, doneThird := s.start(context.Background())
	if second.Err() == nil {
		t.Error("the second search was not cancelled by the third")
	}
	doneSecond()
	doneThird()
	if third.Err() == nil {
		t.Error("done did not cancel the context")
	}
}

//go:build !windows

package main

// Only Windows' message filter keeps a normal launch from reaching an
// elevated instance; elsewhere Moraina is never relaunched elevated.

func handOverToElevated() bool               { return false }
func (s *IntegrationService) startHandover() {}
func (s *IntegrationService) stopHandover()  {}

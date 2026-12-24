//go:build !windows

package main

import "syscall"

var errClosedPipe = syscall.EPIPE

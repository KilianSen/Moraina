//go:build !server

package app

// serverMode: this is a server build (servermode.go). The desktop app is
// not.
const serverMode = false

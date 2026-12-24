//go:build !windows && !linux && !darwin

package watch

func start(*Watcher, Options) error {
	return unavailable("this system does not report changes to Moraina")
}

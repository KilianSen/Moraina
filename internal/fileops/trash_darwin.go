package fileops

import (
	"errors"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// NSFileManager is called through purego, like the rest of Moraina's
// macOS code, so that this builds without cgo.

var foundation struct {
	once sync.Once
	err  error

	pool, fileManager, nsString, nsURL objc.ID

	selNew, selDrain, selString, selFileURL, selDefault, selTrash, selDesc, selUTF8 objc.SEL
}

func loadFoundation() error {
	foundation.once.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation",
			purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			foundation.err = err
			return
		}
		f := &foundation
		f.pool = objc.ID(objc.GetClass("NSAutoreleasePool"))
		f.fileManager = objc.ID(objc.GetClass("NSFileManager"))
		f.nsString = objc.ID(objc.GetClass("NSString"))
		f.nsURL = objc.ID(objc.GetClass("NSURL"))
		if f.pool == 0 || f.fileManager == 0 || f.nsString == 0 || f.nsURL == 0 {
			f.err = errors.New("the Foundation classes are missing")
			return
		}
		f.selNew = objc.RegisterName("new")
		f.selDrain = objc.RegisterName("drain")
		f.selString = objc.RegisterName("stringWithUTF8String:")
		f.selFileURL = objc.RegisterName("fileURLWithPath:")
		f.selDefault = objc.RegisterName("defaultManager")
		f.selTrash = objc.RegisterName("trashItemAtURL:resultingItemURL:error:")
		f.selDesc = objc.RegisterName("localizedDescription")
		f.selUTF8 = objc.RegisterName("UTF8String")
	})
	return foundation.err
}

// fileManagerTrash moves path to the Trash of its volume with
// -[NSFileManager trashItemAtURL:resultingItemURL:error:], which needs no
// permission beyond access to the file but does not record the original
// location, so Finder offers no "Put Back" for it.
func fileManagerTrash(path string) error {
	if err := loadFoundation(); err != nil {
		return err
	}
	f := &foundation
	// An autorelease pool belongs to its thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := f.pool.Send(f.selNew)
	defer pool.Send(f.selDrain)
	str := f.nsString.Send(f.selString, path)
	if str == 0 {
		return errors.New("the path is not valid UTF-8")
	}
	url := f.nsURL.Send(f.selFileURL, str)
	fm := f.fileManager.Send(f.selDefault)
	var nserr objc.ID
	if objc.Send[bool](fm, f.selTrash, url, uintptr(0), &nserr) {
		return nil
	}
	if nserr == 0 {
		return errors.New("NSFileManager could not move it to the Trash")
	}
	return errors.New(objc.Send[string](nserr.Send(f.selDesc), f.selUTF8))
}

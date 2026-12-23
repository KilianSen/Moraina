package watch

import (
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ejecting a drive: the watch holds the watched folder open, and Windows
// refuses to eject (or "safely remove") a drive while a handle on it is
// open. So each watch registers for device notifications on its handle
// (RegisterDeviceNotification with DBT_DEVTYP_HANDLE), sent to a hidden
// message-only window of its own thread here:
//
//   - DBT_DEVICEQUERYREMOVE: the drive is about to be removed. The watch
//     cancels its read and closes the handle before the window procedure
//     returns, so the removal goes ahead.
//   - DBT_DEVICEQUERYREMOVEFAILED: the removal was vetoed (by another
//     program). The watch opens the folder again and reports an overflow
//     of the root: changes made meanwhile were not seen.
//   - DBT_DEVICEREMOVECOMPLETE (or REMOVEPENDING): the drive is gone; the
//     watch stops with ErrDriveRemoved.
//
// Renaming the watched folder works while it is watched (the handle allows
// FILE_SHARE_DELETE); renaming a folder above it does not, on Windows, as
// long as any handle inside is open. There is no notification for that:
// the frontend offers to stop watching instead.

const (
	wmDeviceChange             = 0x0219
	dbtDeviceQueryRemove       = 0x8001
	dbtDeviceQueryRemoveFailed = 0x8002
	dbtDeviceRemovePending     = 0x8003
	dbtDeviceRemoveComplete    = 0x8004
	dbtDevtypHandle            = 6
	deviceNotifyWindowHandle   = 0
	broadcastQueryDeny         = 0x424D5144
)

// hwndMessage is HWND_MESSAGE: the parent of message-only windows.
const hwndMessage = ^uintptr(2)

var (
	user32                          = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW            = user32.NewProc("RegisterClassExW")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procRegisterDeviceNotificationW = user32.NewProc("RegisterDeviceNotificationW")
	procUnregisterDeviceNotify      = user32.NewProc("UnregisterDeviceNotification")
)

// devBroadcastHandle is DEV_BROADCAST_HANDLE.
type devBroadcastHandle struct {
	size       uint32
	devType    uint32
	reserved   uint32
	handle     windows.Handle
	hdevnotify uintptr
	eventGUID  windows.GUID
	nameOffset int32
	data       [1]byte
}

// wndClassEx is WNDCLASSEXW.
type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

// msg is MSG.
type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

// What the notifier tells a watch.
type devEvent int32

const (
	devRemoving devEvent = iota + 1 // close the handle now
	devVetoed                       // open it again
	devGone                         // stop
)

// notifier owns the message-only window the device notifications go to.
type notifier struct {
	once    sync.Once
	hwnd    uintptr
	err     error
	mu      sync.Mutex
	watches map[uintptr]*winWatch // by notification handle
}

var devices notifier

// start creates the window on a thread of its own, once.
func (n *notifier) start() error {
	n.once.Do(func() {
		ready := make(chan struct{})
		go n.run(ready)
		<-ready
	})
	return n.err
}

func (n *notifier) run(ready chan struct{}) {
	runtime.LockOSThread() // the window belongs to this thread for good
	fail := func(err error) {
		n.err = err
		close(ready)
	}
	name, _ := windows.UTF16PtrFromString("DiskVisDeviceWatch")
	var inst windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &inst); err != nil {
		fail(err)
		return
	}
	wc := wndClassEx{wndProc: windows.NewCallback(n.wndProc), instance: inst, className: name}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		fail(err)
		return
	}
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0,
		hwndMessage, 0, uintptr(inst), 0)
	if hwnd == 0 {
		fail(err)
		return
	}
	n.hwnd = hwnd
	n.watches = map[uintptr]*winWatch{}
	close(ready)
	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 { // GetMessage returns a BOOL: -1 on error, 0 for WM_QUIT
			return
		}
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m))) // returns the window procedure's result
	}
}

// register asks for the device notifications of ww's handle; 0 if that
// is not possible (the watch then works, but holds the drive).
func (n *notifier) register(ww *winWatch) uintptr {
	if n.start() != nil {
		return 0
	}
	f := devBroadcastHandle{devType: dbtDevtypHandle, handle: ww.dir}
	f.size = uint32(unsafe.Sizeof(f))
	n.mu.Lock()
	defer n.mu.Unlock()
	h, _, _ := procRegisterDeviceNotificationW.Call(n.hwnd, uintptr(unsafe.Pointer(&f)), deviceNotifyWindowHandle)
	if h != 0 {
		n.watches[h] = ww
	}
	return h
}

// unregister ends the notifications of h.
func (n *notifier) unregister(h uintptr) {
	if h == 0 {
		return
	}
	n.mu.Lock()
	delete(n.watches, h)
	n.mu.Unlock()
	_, _, _ = procUnregisterDeviceNotify.Call(h) // nothing to do if it fails
}

func (n *notifier) wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	if message == wmDeviceChange && lParam != 0 {
		// lParam points to a DEV_BROADCAST_HDR; a handle's is a DEV_BROADCAST_HANDLE.
		hdr := *(**devBroadcastHandle)(unsafe.Pointer(&lParam))
		if hdr.devType == dbtDevtypHandle {
			n.mu.Lock()
			ww := n.watches[hdr.hdevnotify]
			n.mu.Unlock()
			if ww != nil {
				switch wParam {
				case dbtDeviceQueryRemove:
					if !ww.device(devRemoving) {
						return broadcastQueryDeny
					}
					return 1
				case dbtDeviceQueryRemoveFailed:
					ww.device(devVetoed)
					return 1
				case dbtDeviceRemovePending, dbtDeviceRemoveComplete:
					ww.device(devGone)
					return 1
				}
			}
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// deviceWait caps how long the window procedure waits for a watch to let
// go of its handle.
const deviceWait = 5 * time.Second

// device hands ev to the watch's loop. For devRemoving it waits until the
// handle is closed, and reports whether it was in time.
func (ww *winWatch) device(ev devEvent) bool {
	ww.devMu.Lock()
	if ww.exited.Load() {
		// The watch stopped: its handle is closed already.
		ww.devMu.Unlock()
		return true
	}
	ww.devNext = ev
	// The watch may stop and close ackEv once devMu is let go: wait on a
	// handle of our own to the same event.
	var ack windows.Handle
	if ev == devRemoving {
		self := windows.CurrentProcess()
		if err := windows.DuplicateHandle(self, ww.ackEv, self, &ack, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
			ww.devMu.Unlock()
			return false
		}
		defer func() { _ = windows.CloseHandle(ack) }()
	}
	err := windows.SetEvent(ww.devEv)
	ww.devMu.Unlock()
	if err != nil {
		return false
	}
	if ev != devRemoving {
		return true
	}
	r, err := windows.WaitForSingleObject(ack, uint32(deviceWait.Milliseconds()))
	// A watch that stopped meanwhile has closed its handle too.
	return (err == nil && r == windows.WAIT_OBJECT_0) || ww.exited.Load()
}

// takeDevice returns the last device event handed to the loop.
func (ww *winWatch) takeDevice() devEvent {
	ww.devMu.Lock()
	defer ww.devMu.Unlock()
	ev := ww.devNext
	ww.devNext = 0
	return ev
}

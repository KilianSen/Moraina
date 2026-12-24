package fileops

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// An elevated Moraina must not open files with its own token: a document
// would open in an application running as administrator, and a program or
// script would run as administrator without Windows asking. It asks the
// desktop's Explorer to open them instead (IShellDispatch2::ShellExecute),
// which runs them as the signed-in user, as a double-click in Explorer
// does. See Raymond Chen, "How can I launch an unelevated process from my
// elevated process and vice versa?".

// ErrOpenElevated is returned when an elevated Moraina cannot hand a file
// to Explorer to open.
var ErrOpenElevated = errors.New("Moraina runs as administrator and could not ask Explorer to open this; " + //nolint:staticcheck // ST1005: shown to the user, starts with the product name
	"open it from Explorer instead")

var (
	clsidShellWindows       = windows.GUID{Data1: 0x9BA05972, Data2: 0xF6A8, Data3: 0x11CF, Data4: [8]byte{0xA4, 0x42, 0x00, 0xA0, 0xC9, 0x0A, 0x8F, 0x39}}
	iidIShellWindows        = windows.GUID{Data1: 0x85CB6900, Data2: 0x4D95, Data3: 0x11CF, Data4: [8]byte{0x96, 0x0C, 0x00, 0x80, 0xC7, 0xF4, 0xEE, 0x85}}
	iidIServiceProvider     = windows.GUID{Data1: 0x6D5140C1, Data2: 0x7436, Data3: 0x11CE, Data4: [8]byte{0x80, 0x34, 0x00, 0xAA, 0x00, 0x60, 0x09, 0xFA}}
	sidSTopLevelBrowser     = windows.GUID{Data1: 0x4C96BE40, Data2: 0x915C, Data3: 0x11CF, Data4: [8]byte{0x99, 0xD3, 0x00, 0xAA, 0x00, 0x4A, 0xE8, 0x37}}
	iidIShellBrowser        = windows.GUID{Data1: 0x000214E2, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDispatch            = windows.GUID{Data1: 0x00020400, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellFolderViewDual = windows.GUID{Data1: 0xE7A1AF80, Data2: 0x4D96, Data3: 0x11CF, Data4: [8]byte{0x96, 0x0C, 0x00, 0x80, 0xC7, 0xF4, 0xEE, 0x85}}
	iidIShellDispatch2      = windows.GUID{Data1: 0xA4C6892C, Data2: 0x3BA9, Data3: 0x11D2, Data4: [8]byte{0x9D, 0xEA, 0x00, 0xC0, 0x4F, 0xB1, 0x61, 0x62}}
)

// errNoDesktop: no Explorer shows the desktop (Explorer is not running,
// or a session without a desktop).
var errNoDesktop = errors.New("the desktop's Explorer window was not found")

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	oleaut32             = windows.NewLazySystemDLL("oleaut32.dll")
	procSysAllocString   = oleaut32.NewProc("SysAllocString")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
)

// Vtable slots (shobjidl.h, shldisp.h, servprov.h).
const (
	slotQueryInterface   = 0
	slotRelease          = 2
	slotFindWindowSW     = 15 // IShellWindows
	slotQueryService     = 3  // IServiceProvider
	slotQueryActiveView  = 15 // IShellBrowser::QueryActiveShellView
	slotGetItemObject    = 15 // IShellView
	slotGetApplication   = 7  // IShellFolderViewDual::get_Application
	slotShellExecuteDisp = 31 // IShellDispatch2::ShellExecute
	clsctxLocalServer    = 0x4
	swcDesktop           = 8 // SWC_DESKTOP
	swfoNeedDispatch     = 1 // SWFO_NEEDDISPATCH
	svgioBackground      = 0 // SVGIO_BACKGROUND
	vtI4                 = 3
	vtBSTR               = 8
	csidlDesktop         = 0
	sFalse               = 1
	comMethodCount       = 32
)

// variant is a VARIANT on 64-bit Windows (24 bytes): a by-value VARIANT
// argument is passed as a pointer to a copy there, so pointers are passed.
type variant struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

// comObject is any COM interface pointer.
type comObject struct {
	vtbl *[comMethodCount]uintptr
}

// call invokes vtable slot with args. Callers pass out-parameters and
// structures as uintptr(unsafe.Pointer(&x)) written in the argument list;
// the uintptrescapes directive below moves those variables to the heap and
// keeps them alive for the call, as it does for syscall.SyscallN. Without it they would stay
// on the goroutine stack, which may move between the conversion and the
// COM call, and Explorer would write the result to the old address.
//
//go:uintptrescapes
func (o *comObject) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	if hr == sFalse {
		return errNoDesktop
	}
	return nil
}

func (o *comObject) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.vtbl[slotRelease], uintptr(unsafe.Pointer(o)))
	}
}

func (o *comObject) query(iid *windows.GUID) (*comObject, error) {
	var out *comObject
	if err := o.call(slotQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))); err != nil {
		return nil, err
	}
	return out, nil
}

// desktopShell returns the IShellDispatch2 of the desktop's Explorer.
// Caller holds COM (withCOM).
func desktopShell() (*comObject, error) {
	var windowsList *comObject
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellWindows)), 0, clsctxLocalServer,
		uintptr(unsafe.Pointer(&iidIShellWindows)), uintptr(unsafe.Pointer(&windowsList)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("ShellWindows: %w", syscall.Errno(uint32(hr)))
	}
	defer windowsList.release()

	loc := variant{vt: vtI4, val: csidlDesktop}
	var empty variant
	var hwnd int32
	var disp *comObject
	if err := windowsList.call(slotFindWindowSW, uintptr(unsafe.Pointer(&loc)), uintptr(unsafe.Pointer(&empty)),
		swcDesktop, uintptr(unsafe.Pointer(&hwnd)), swfoNeedDispatch, uintptr(unsafe.Pointer(&disp))); err != nil {
		return nil, err
	}
	if disp == nil {
		return nil, errNoDesktop
	}
	defer disp.release()

	sp, err := disp.query(&iidIServiceProvider)
	if err != nil {
		return nil, err
	}
	defer sp.release()
	var browser *comObject
	if err := sp.call(slotQueryService, uintptr(unsafe.Pointer(&sidSTopLevelBrowser)),
		uintptr(unsafe.Pointer(&iidIShellBrowser)), uintptr(unsafe.Pointer(&browser))); err != nil {
		return nil, err
	}
	defer browser.release()
	var view *comObject
	if err := browser.call(slotQueryActiveView, uintptr(unsafe.Pointer(&view))); err != nil {
		return nil, err
	}
	defer view.release()
	var bg *comObject
	if err := view.call(slotGetItemObject, svgioBackground, uintptr(unsafe.Pointer(&iidIDispatch)),
		uintptr(unsafe.Pointer(&bg))); err != nil {
		return nil, err
	}
	defer bg.release()
	folderView, err := bg.query(&iidIShellFolderViewDual)
	if err != nil {
		return nil, err
	}
	defer folderView.release()
	var app *comObject
	if err := folderView.call(slotGetApplication, uintptr(unsafe.Pointer(&app))); err != nil {
		return nil, err
	}
	defer app.release()
	return app.query(&iidIShellDispatch2)
}

// bstr allocates a BSTR; free it with freeBSTR.
func bstr(s string) (uintptr, error) {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0, err
	}
	b, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(p)))
	if b == 0 {
		return 0, errors.New("out of memory")
	}
	return b, nil
}

func freeBSTR(b uintptr) { _, _, _ = procSysFreeString.Call(b) }

// shellExecuteAsUser runs the default action on file (with args, "" for
// none) through the desktop's Explorer, so that it runs as the signed-in
// user even from an elevated process. show is an SW_ value.
func shellExecuteAsUser(file, args string, show int32) error {
	return withCOM(func() error {
		shell, err := desktopShell()
		if err != nil {
			return err
		}
		defer shell.release()
		f, err := bstr(file)
		if err != nil {
			return err
		}
		defer freeBSTR(f)
		var vArgs, vDir, vOp variant
		if args != "" {
			a, err := bstr(args)
			if err != nil {
				return err
			}
			defer freeBSTR(a)
			vArgs = variant{vt: vtBSTR, val: a}
		}
		vShow := variant{vt: vtI4, val: uintptr(show)}
		return shell.call(slotShellExecuteDisp, f, uintptr(unsafe.Pointer(&vArgs)), uintptr(unsafe.Pointer(&vDir)),
			uintptr(unsafe.Pointer(&vOp)), uintptr(unsafe.Pointer(&vShow)))
	})
}

// openAsUser opens path for an elevated Moraina, as the signed-in user.
func openAsUser(path string) error {
	if err := shellExecuteAsUser(path, "", windows.SW_SHOWNORMAL); err != nil {
		return &fs.PathError{Op: "open", Path: path, Err: fmt.Errorf("%w (%w)", ErrOpenElevated, err)}
	}
	return nil
}

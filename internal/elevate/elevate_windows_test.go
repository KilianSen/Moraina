package elevate

import (
	"errors"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestRelaunch checks what Relaunch asks the shell for, without asking.
func TestRelaunch(t *testing.T) {
	var got struct{ verb, file, params, dir string }
	var result error
	old := shellExecute
	t.Cleanup(func() { shellExecute = old })
	shellExecute = func(info *shellExecuteInfo) error {
		got.verb = windows.UTF16PtrToString(info.verb)
		got.file = windows.UTF16PtrToString(info.file)
		got.params = windows.UTF16PtrToString(info.parameters)
		got.dir = windows.UTF16PtrToString(info.directory)
		return result
	}

	if err := Relaunch([]string{"--scan", `C:\Program Files\x "y"\`}, 0); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if got.verb != "runas" || got.file != exe || got.dir == "" {
		t.Errorf("got %+v", got)
	}
	if want := `--scan "C:\Program Files\x \"y\"\\"`; got.params != want {
		t.Errorf("parameters = %s, want %s", got.params, want)
	}

	result = windows.ERROR_CANCELLED
	if err := Relaunch([]string{"--scan", `C:\`}, 0); !errors.Is(err, ErrCancelled) {
		t.Errorf("declined prompt: %v, want ErrCancelled", err)
	}
	result = windows.ERROR_FILE_NOT_FOUND
	if err := Relaunch(nil, 0); err == nil || errors.Is(err, ErrCancelled) {
		t.Errorf("failure: %v", err)
	}
}

func TestStructSize(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit only")
	}
	// sizeof(SHELLEXECUTEINFOW) on 64-bit Windows.
	if size := unsafe.Sizeof(shellExecuteInfo{}); size != 112 {
		t.Errorf("size = %d, want 112", size)
	}
}

// TestShellExecuteLayout runs a real ShellExecuteExW, with the "open" verb
// (no UAC prompt), to check the struct layout and the parameters: cmd.exe
// exits with the code it was given.
func TestShellExecuteLayout(t *testing.T) {
	const seeMaskNoCloseProcess = 0x40
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	ptr := func(s string) *uint16 {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	info := shellExecuteInfo{
		fMask:      seeMaskNoAsync | seeMaskNoCloseProcess,
		verb:       ptr("open"),
		file:       ptr(sys + `\cmd.exe`),
		parameters: ptr("/d /c exit 7"),
		show:       windows.SW_HIDE,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	if err := shellExecute(&info); err != nil {
		t.Fatal(err)
	}
	if info.process == 0 {
		t.Fatal("no process handle")
	}
	defer func() { _ = windows.CloseHandle(info.process) }()
	if _, err := windows.WaitForSingleObject(info.process, 10000); err != nil {
		t.Fatal(err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		t.Fatal(err)
	}
	if code != 7 {
		t.Errorf("exit code = %d, want 7", code)
	}
}

package elevate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dataDirSDDL is the security descriptor of the elevated instance's
// WebView2 data folder: owned by the Administrators, full control for
// SYSTEM, the Administrators and the account Moraina runs as, nothing
// inherited from the profile. WebView2 needs the account itself: a folder
// for SYSTEM and the Administrators alone fails with "Microsoft Edge
// cannot read and write to its data directory" (its browser process does
// not use the Administrators group). That also means a folder only
// elevated processes can write is not possible, so the folder is guarded
// against links and foreign owners, not against the user's own programs.
func dataDirSDDL(user *windows.SID) string {
	return "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user.String() + ")"
}

// heldDirs keeps the handles of the folders secureDir checked open for
// the life of the process, so that they cannot be renamed or replaced
// (they are opened without FILE_SHARE_DELETE) after the check.
var heldDirs struct {
	mu      sync.Mutex
	handles []windows.Handle
}

// secureDir makes dir a folder only trusted accounts can write to, so a
// process at medium integrity cannot plant content in it for an elevated
// one: it creates dir with the security descriptor sddl, or checks that
// an existing dir is a real folder (not a link) owned by one of trusted
// whose DACL grants access to trusted accounts only. A folder failing the
// check is renamed aside and created anew. The folder is held open until
// the process ends.
func secureDir(dir, sddl string, trusted []*windows.SID) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
		err := windows.CreateDirectory(p, &sa)
		if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
		h, err := holdDir(p)
		if err != nil {
			return fmt.Errorf("opening %s: %w", dir, err)
		}
		if terr := trustedDir(h, trusted); terr == nil {
			heldDirs.mu.Lock()
			heldDirs.handles = append(heldDirs.handles, h)
			heldDirs.mu.Unlock()
			return nil
		} else if attempt > 0 {
			_ = windows.CloseHandle(h)
			return fmt.Errorf("%s: %w", dir, terr)
		}
		_ = windows.CloseHandle(h)
		// Someone else made it: keep it for inspection, out of the way.
		aside, err := windows.UTF16PtrFromString(dir + ".untrusted-" + strconv.FormatInt(time.Now().UnixNano(), 36))
		if err != nil {
			return err
		}
		if err := windows.MoveFileEx(p, aside, 0); err != nil {
			return fmt.Errorf("moving the untrusted %s aside: %w", dir, err)
		}
	}
}

// realDir creates dir if it is missing and holds it open until the
// process ends (see heldDirs), refusing a link (junction or symbolic link)
// or a file. The elevated instance creates and removes folders in it, and
// it is in the user's profile, where any program the user runs could
// replace it with a junction to a folder only administrators may change.
func realDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	h, err := holdDir(p)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dir, err)
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		_ = windows.CloseHandle(h)
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(h)
		return fmt.Errorf("%s: %w: not a plain folder", dir, errUntrusted)
	}
	heldDirs.mu.Lock()
	heldDirs.handles = append(heldDirs.handles, h)
	heldDirs.mu.Unlock()
	return nil
}

// removeTrustedDir removes the folder dir if it is a real folder (not a
// link) that only trusted accounts can change, so that nobody else can
// put a link into it while it is emptied; it is held open meanwhile, so
// it cannot be swapped either. Anything else is left alone. Its parent
// must be held (realDir).
func removeTrustedDir(dir string, trusted []*windows.SID) error {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	h, err := holdDir(p)
	if err != nil {
		return err // most likely gone already
	}
	if err := trustedDir(h, trusted); err != nil {
		_ = windows.CloseHandle(h)
		return err
	}
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, e.Name())))
	}
	_ = windows.CloseHandle(h)
	if err != nil {
		return err
	}
	return os.Remove(dir)
}

// holdDir opens a folder itself (not what a link points to), for reading
// its security, without letting it be deleted or renamed while open.
// FILE_LIST_DIRECTORY matters: a handle with only READ_CONTROL and
// FILE_READ_ATTRIBUTES takes no part in share checks, so it would not
// stop a rename.
func holdDir(p *uint16) (windows.Handle, error) {
	return windows.CreateFile(p, windows.FILE_LIST_DIRECTORY|windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// errUntrusted describes a folder that fails the check.
var errUntrusted = errors.New("the folder is not protected from other programs")

// trustedDir checks the open folder h: a directory, not a reparse point
// (a junction or symbolic link), owned by a trusted account, with a DACL
// that allows only trusted accounts.
func trustedDir(h windows.Handle, trusted []*windows.SID) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("%w: not a plain folder", errUntrusted)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !anySID(owner, trusted) {
		return fmt.Errorf("%w: owned by another account", errUntrusted)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil { // a NULL DACL allows everyone everything
		return fmt.Errorf("%w: no access list", errUntrusted)
	}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue // denying never lets anyone in
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) // the SID starts at SidStart in an ACCESS_ALLOWED_ACE
			if !anySID(sid, trusted) {
				return fmt.Errorf("%w: %s may change it", errUntrusted, sid)
			}
		default:
			// Object, callback and other entries are not expected here.
			return fmt.Errorf("%w: unexpected access entry type %d", errUntrusted, ace.Header.AceType)
		}
	}
	return nil
}

func anySID(sid *windows.SID, list []*windows.SID) bool {
	for _, s := range list {
		if s != nil && sid.Equals(s) {
			return true
		}
	}
	return false
}

// dataDirSIDs are the accounts trusted with the elevated instance's data:
// SYSTEM, the Administrators and the account Moraina runs as. The latter
// is returned separately for dataDirSDDL.
func dataDirSIDs() (trusted []*windows.SID, user *windows.SID, err error) {
	admins, err := adminSIDs()
	if err != nil {
		return nil, nil, err
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, nil, err
	}
	return append(admins, u.User.Sid), u.User.Sid, nil
}

// adminSIDs are SYSTEM and the Administrators:
// SYSTEM and the Administrators group.
func adminSIDs() ([]*windows.SID, error) {
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return nil, err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, err
	}
	return []*windows.SID{system, admins}, nil
}

package owner

import (
	"strings"

	"golang.org/x/sys/windows"
)

func of(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return "", err
	}
	// The link itself, not its target; READ_CONTROL alone neither reads
	// data nor recalls a cloud placeholder.
	h, err := windows.CreateFile(p, windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_OPEN_NO_RECALL, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h) //nolint:errcheck // read-only handle
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	sid, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	key := sid.String()
	return names.name(key, func() string {
		account, domain, _, err := sid.LookupAccount("")
		switch {
		case err != nil || account == "":
			return key
		case domain == "":
			return account
		default:
			return domain + `\` + account
		}
	}), nil
}

// longPath adds the \\?\ prefix so paths longer than MAX_PATH work.
func longPath(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + path[2:]
	default:
		return `\\?\` + path
	}
}

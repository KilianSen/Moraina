package elevate

import "golang.org/x/sys/windows"

// CurrentUser returns the SID of the user this process runs as, "" if
// unknown.
func CurrentUser() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

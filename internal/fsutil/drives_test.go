package fsutil

import "testing"

func TestDosTarget(t *testing.T) {
	for _, tc := range []struct{ target, want string }{
		{`\??\C:\Users\me\proj`, `C:\Users\me\proj`},
		{`\??\C:\`, `C:\`},
		{`\??\UNC\server\share\dir`, `\\server\share\dir`},
		{`\??\UNC\localhost\D$\data`, `D:\data`},
		{`\Device\HarddiskVolume3`, ""},
		{`\Device\LanmanRedirector\;Z:0000000000012345\server\share`, `\\server\share`},
		{`\Device\LanmanRedirector\;Z:0000000000012345\server\share\sub dir`, `\\server\share\sub dir`},
		{`\Device\LanmanRedirector\;Y:000000000001a2b3\localhost\C$`, `C:\`},
		{`\Device\LanmanRedirector\;Y:000000000001a2b3\127.0.0.1\c$\Users`, `C:\Users`},
		{`\Device\LanmanRedirector\;Y:000000000001a2b3\MYPC\C$\Users`, `C:\Users`},
		{`\Device\LanmanRedirector\;Y:000000000001a2b3\otherpc\C$\Users`, `\\otherpc\C$\Users`},
		{`\Device\LanmanRedirector\;Y:000000000001a2b3\localhost\share`, `\\localhost\share`},
		{`\Device\WebDavRedirector\;W:0000000000012345\host@SSL\DavWWWRoot`, `\\host@SSL\DavWWWRoot`},
		{`\Device\LanmanRedirector\;Z:0000000000012345`, ""},
		{`\Device\Floppy0`, ""},
		{``, ""},
	} {
		if got := dosTarget(tc.target, "mypc"); got != tc.want {
			t.Errorf("dosTarget(%q) = %q, want %q", tc.target, got, tc.want)
		}
	}
}

func TestReplaceDrive(t *testing.T) {
	for _, tc := range []struct{ path, root, want string }{
		{`S:\a\b`, `C:\Users\me`, `C:\Users\me\a\b`},
		{`S:\`, `C:\Users\me`, `C:\Users\me\`},
		{`S:`, `C:\Users\me`, `C:\Users\me\`},
		{`S:\a`, `C:\`, `C:\a`},
		{`Z:\a`, `\\server\share`, `\\server\share\a`},
	} {
		if got := replaceDrive(tc.path, tc.root); got != tc.want {
			t.Errorf("replaceDrive(%q, %q) = %q, want %q", tc.path, tc.root, got, tc.want)
		}
	}
}

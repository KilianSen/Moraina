package update

import "testing"

func TestSelectAsset(t *testing.T) {
	names := []string{
		"moraina-2026.12.3-windows-amd64-setup.exe",
		"moraina-2026.12.3-windows-amd64-portable.exe",
		"moraina-2026.12.3-macos-universal.zip",
		"moraina-2026.12.3-linux-x86_64.AppImage",
		"moraina-2026.12.3-linux-amd64.deb",
		"moraina-cli-2026.12.3-windows-amd64.exe",
		"SHA256SUMS", "SHA256SUMS.sig",
	}
	rel := &Release{TagName: "v2026.12.3"}
	for _, n := range names {
		rel.Assets = append(rel.Assets, Asset{Name: n})
	}
	cases := []struct {
		t    Target
		want string
	}{
		{Target{"windows", "amd64", KindInstaller}, names[0]},
		{Target{"windows", "amd64", KindPortable}, names[1]},
		{Target{"darwin", "arm64", KindMacApp}, names[2]},
		{Target{"darwin", "amd64", KindMacApp}, names[2]},
		{Target{"linux", "amd64", KindAppImage}, names[3]},
		{Target{"linux", "amd64", KindPackage}, ""},
		{Target{"linux", "arm64", KindAppImage}, ""},
		{Target{"windows", "arm64", KindPortable}, ""},
		{Target{"darwin", "arm64", KindPackage}, ""},
	}
	for _, c := range cases {
		a, ok := SelectAsset(rel, c.t)
		if a.Name != c.want || ok != (c.want != "") {
			t.Errorf("%+v: got %q, %v; want %q", c.t, a.Name, ok, c.want)
		}
	}
	// Another release's file is not taken.
	old := &Release{TagName: "v2026.12.4", Assets: rel.Assets}
	if _, ok := SelectAsset(old, Target{"windows", "amd64", KindPortable}); ok {
		t.Error("picked a file of another version")
	}
	if _, ok := SelectAsset(&Release{TagName: "nightly", Assets: rel.Assets}, Target{"windows", "amd64", KindPortable}); ok {
		t.Error("picked a file of a release without a version")
	}
	if KindPackage.Installs() || !KindAppImage.Installs() {
		t.Error("Installs is wrong")
	}
}

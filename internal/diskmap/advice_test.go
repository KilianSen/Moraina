package diskmap

import (
	"strings"
	"testing"

	"diskvis/internal/drive"
)

func TestAdvise(t *testing.T) {
	frag := func(p float64) *Summary { return &Summary{Percent: p, Files: 100, Fragmented: 20} }
	ssd := drive.Info{Kind: drive.KindSSD, TrimSupported: new(true), TrimEnabled: new(true)}
	hdd := drive.Info{Kind: drive.KindHDD}
	for _, tc := range []struct {
		name    string
		in      AdviceInput
		level   string // of the first advice
		command string // in any advice; "" for none
		title   string // in any advice
	}{
		{"network", AdviceInput{OS: "windows", Network: true, Drive: hdd}, LevelOK, "", "Network drive"},
		{"apfs", AdviceInput{OS: "darwin", FS: "apfs", Drive: ssd}, LevelOK, "", "copy"},
		{"windows ssd", AdviceInput{OS: "windows", FS: "NTFS", Mount: `C:\`, Drive: ssd, Summary: frag(40)}, LevelOK, "", "TRIM is on"},
		{"windows ssd trim off", AdviceInput{OS: "windows", FS: "NTFS", Drive: drive.Info{Kind: drive.KindSSD, TrimEnabled: new(false)}}, LevelOK, "fsutil behavior set DisableDeleteNotify NTFS 0", "TRIM is turned off"},
		{"windows refs trim off", AdviceInput{OS: "windows", FS: "ReFS", Drive: drive.Info{Kind: drive.KindSSD, TrimEnabled: new(false)}}, LevelOK, "fsutil behavior set DisableDeleteNotify ReFS 0", "TRIM is turned off"},
		{"luks blocks trim", AdviceInput{OS: "linux", FS: "ext4", Drive: drive.Info{Kind: drive.KindSSD, TrimSupported: new(true), TrimLayer: "dm-0 (cryptroot)"}}, LevelOK, "", "dm-0 (cryptroot) between"},
		{"mac ssd", AdviceInput{OS: "darwin", FS: "hfs", Drive: ssd}, LevelOK, "", "third-party SSDs only"},
		{"ssd no trim", AdviceInput{OS: "linux", FS: "ext4", Drive: drive.Info{Kind: drive.KindSSD, TrimSupported: new(false)}}, LevelOK, "", "no TRIM"},
		{"linux ssd", AdviceInput{OS: "linux", FS: "ext4", Mount: "/", Drive: ssd}, LevelOK, "systemctl enable --now fstrim.timer", "Make sure TRIM runs"},
		{"windows hdd low", AdviceInput{OS: "windows", FS: "NTFS", Mount: `D:\`, Drive: hdd, Summary: frag(2)}, LevelOK, "", "2.0% fragmented Of the scanned files"},
		{"windows hdd mid", AdviceInput{OS: "windows", FS: "NTFS", Mount: `D:\`, Drive: hdd, Summary: frag(7)}, LevelInfo, "", "7.0% fragmented"},
		{"windows hdd high", AdviceInput{OS: "windows", FS: "NTFS", Mount: `D:\`, Drive: hdd, Summary: frag(25)}, LevelWarn, "defrag D: /O /U /V", "Restore points"},
		{"windows hdd mount point", AdviceInput{OS: "windows", FS: "NTFS", Mount: `D:\Mounts\Old Disk\`, Drive: hdd, Summary: frag(25)}, LevelWarn, `defrag "D:\Mounts\Old Disk" /O /U /V`, "of the 100 scanned files"},
		{"windows hdd exfat", AdviceInput{OS: "windows", FS: "exFAT", Mount: `E:\`, Drive: hdd, Summary: frag(25)}, LevelWarn, "defrag E: /O /U /V", ""},
		{"ext4 hdd high", AdviceInput{OS: "linux", FS: "ext4", Mount: "/mnt/my disk", Drive: hdd, Summary: frag(30)}, LevelWarn, "e4defrag '/mnt/my disk'", ""},
		{"ext3 hdd high", AdviceInput{OS: "linux", FS: "ext3", Mount: "/old", Drive: hdd, Summary: frag(30)}, LevelInfo, "", "ext4 only"},
		{"ext unknown hdd high", AdviceInput{OS: "linux", FS: "ext2/3/4", Mount: "/old", Drive: hdd, Summary: frag(30)}, LevelInfo, "", "ext4 only"},
		{"xfs hdd high", AdviceInput{OS: "linux", FS: "xfs", Mount: "/data", Drive: hdd, Summary: frag(30)}, LevelWarn, "xfs_fsr -v /data", ""},
		{"btrfs hdd", AdviceInput{OS: "linux", FS: "btrfs", Mount: "/data", Drive: hdd, Summary: frag(30)}, LevelWarn, "btrfs filesystem defragment -r -v /data", "unshares"},
		{"ntfs on linux", AdviceInput{OS: "linux", FS: "ntfs3", Mount: "/mnt/win", Drive: hdd, Summary: frag(30)}, LevelInfo, "", "fragmented"},
		{"hdd not analyzed", AdviceInput{OS: "linux", FS: "ext4", Drive: hdd}, LevelInfo, "", "Hard disk"},
		{"unknown kind", AdviceInput{OS: "windows", FS: "NTFS", Drive: drive.Info{Kind: drive.KindUnknown}, Summary: frag(30)}, LevelInfo, "", "Drive type unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Advise(tc.in)
			if len(got) == 0 {
				t.Fatal("no advice")
			}
			if got[0].Level != tc.level {
				t.Errorf("level %q, want %q: %+v", got[0].Level, tc.level, got)
			}
			var commands []string
			titles := make([]string, 0, len(got))
			for _, a := range got {
				if a.Command != "" {
					commands = append(commands, a.Command)
					if !a.Admin {
						t.Errorf("command %q without Admin", a.Command)
					}
				}
				titles = append(titles, a.Title+" "+a.Text)
			}
			if c := strings.Join(commands, "|"); c != tc.command {
				t.Errorf("commands %q, want %q", c, tc.command)
			}
			if !strings.Contains(strings.Join(titles, "|"), tc.title) {
				t.Errorf("no %q in %q", tc.title, titles)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"/data": "/data", "/mnt/my disk": "'/mnt/my disk'", "/it's": `'/it'\''s'`, "": "''"} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

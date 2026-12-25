// Command demofs fills a folder with a believable home folder for the README
// screenshots (tools/screenshots): videos, photo libraries, music, ISOs in
// Downloads, projects with node_modules, .git and build output, documents,
// virtual machines, a few exact duplicates, and modification times spread
// over the years for the Age view.
//
//	go run ./tools/demofs [-now 2026-06-15] [-baseline file.moraina] /home/demo
//
// The tree is written in two steps: the folder as it was three weeks
// before -now, then what changed since (new videos and downloads, a grown
// virtual disk and node_modules, a deleted archive). With -baseline the
// folder is scanned between the two and the scan saved to that file, taken
// at that earlier time, so that comparing the final folder with it fills
// the "Grew most" view. Save it in the autosave folder (scans) of the
// config folder the app will use, and run demofs with MORAINA_CONFIG_DIR
// set to it, so that the scan is sealed with that folder's key.
//
// The big files are sparse: each gets a few kilobytes of data at its start
// (so that no two of them have the same contents by accident) and is then
// extended to its size, which takes no disk space on file systems with
// sparse files (ext4, APFS, Btrfs; NTFS keeps it allocated). The whole tree
// is a few hundred gigabytes in size and takes about 30 MB on disk.
//
// The output is the same on every run: names, sizes and contents come from
// a fixed seed, and the times are fixed offsets from -now, a fixed date by
// default (not today), so that screenshots taken another day show the same
// ages. The folder must not exist yet or be empty.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"moraina/internal/scan"
	"moraina/internal/snapshot"
)

const (
	kB = int64(1) << 10
	mB = int64(1) << 20
	gB = int64(1) << 30
	// day is a day of age.
	day = 24 * time.Hour
	// headLen is how much real data a sparse file starts with.
	headLen = 4 * kB
	// defaultNow is the day the demo folder's times count back from;
	// tools/screenshots stops the app's clock there too.
	defaultNow = "2026-06-15"
	// baselineAge is how long before now the baseline scan was taken.
	baselineAge = 21 * day
	// demoHost is the computer the baseline scan says it was taken on.
	demoHost = "laptop"
)

// gen writes the tree.
type gen struct {
	root string
	rnd  *rand.Rand
	now  time.Time
	// years puts the years into names: {Y} is this year, {Y-1} last
	// year and so on, so that a photo folder's year matches its files'
	// times on every run.
	years *strings.Replacer
	// dirs are the folders made, to set their times last.
	dirs map[string]time.Time
	// files and bytes count what was written.
	files int
	bytes int64
}

func main() {
	now := flag.String("now", defaultNow, "the `day` (YYYY-MM-DD, UTC) the times count back from")
	baseline := flag.String("baseline", "", "scan the folder as it was three weeks before -now and save the scan to `file`")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: demofs [-now YYYY-MM-DD] [-baseline file.moraina] <folder>")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	day, err := time.Parse(time.DateOnly, *now)
	if err != nil {
		fmt.Fprintln(os.Stderr, "demofs: -now:", err)
		os.Exit(2)
	}
	if err := run(flag.Arg(0), day, *baseline); err != nil {
		fmt.Fprintln(os.Stderr, "demofs:", err)
		os.Exit(1)
	}
}

func run(root string, now time.Time, baseline string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(root); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", root)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	g := &gen{
		root: root,
		// A fixed seed: the same tree on every run. Not for security.
		rnd:  rand.New(rand.NewPCG(2026, 12)), //nolint:gosec // G404: deterministic demo data, not a secret
		now:  now.UTC().Truncate(day),
		dirs: map[string]time.Time{},
	}
	pairs := []string{"{Y}", strconv.Itoa(g.now.Year())}
	for i := 1; i <= 10; i++ {
		pairs = append(pairs, fmt.Sprintf("{Y-%d}", i), strconv.Itoa(g.now.Year()-i))
	}
	g.years = strings.NewReplacer(pairs...)
	steps := []func() error{
		g.videos, g.photos, g.pictures, g.music, g.downloads,
		g.webProjects, g.codeProjects, g.mlProject, g.androidProject,
		g.documents, g.machines, g.backups, g.hidden, g.dirTimes,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	if baseline != "" {
		if err := saveBaseline(root, baseline, g.now.Add(-baselineAge)); err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
		fmt.Printf("demofs: baseline scan saved to %s\n", baseline)
	}
	// What changed since the baseline; then the folders' times again.
	if err := g.growth(); err != nil {
		return err
	}
	if err := g.dirTimes(); err != nil {
		return err
	}
	fmt.Printf("demofs: %d files, %.1f GB in %s\n", g.files, float64(g.bytes)/float64(gB), root)
	return nil
}

// saveBaseline scans root and saves the scan to file as taken at at.
func saveBaseline(root, file string, at time.Time) error {
	s, err := scan.Start(root, 1, scan.Options{})
	if err != nil {
		return err
	}
	<-s.Done()
	<-s.Idle()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	meta := snapshot.MetaFor(s, "demofs")
	meta.TakenAt = at.UnixMilli()
	// A fixed computer name, not this one's: the comparison bar shows it,
	// and the screenshots must neither show the name of the computer they
	// were taken on nor change with it (a CI runner's differs every run).
	meta.Host = demoHost
	return snapshot.WriteFile(context.Background(), file, s.Tree, meta)
}

// growth changes the folder as three weeks of use would: new videos and
// downloads, photos of this month, a bigger virtual disk and node_modules,
// build caches, and a deleted download.
func (g *gen) growth() error {
	for _, v := range []struct {
		name   string
		lo, hi int64
		age    int
	}{
		{"Videos/Travel/Japan {Y}/Osaka street food.mp4", 3 * gB, 4 * gB, 12},
		{"Videos/Travel/Japan {Y}/Mount Fuji sunrise.mp4", 2 * gB, 3 * gB, 11},
		{"Videos/Screen recordings/release walkthrough.mp4", 600 * mB, 900 * mB, 4},
		{"Downloads/ubuntu-26.04-desktop-amd64.iso", 6 * gB, 6*gB + 200*mB, 6},
		{"Downloads/llama-3.3-8b-instruct-q5.gguf", 5 * gB, 6 * gB, 3},
		{"Projects/web-dashboard/node_modules/@next/swc-linux-x64-musl/next-swc.node", 110 * mB, 130 * mB, 8},
		{"Projects/web-dashboard/node_modules/next/dist/compiled/next-server.js", 9 * mB, 12 * mB, 8},
	} {
		if err := g.sparse(v.name, g.between(v.lo, v.hi), g.ago(v.age, v.age+1)); err != nil {
			return err
		}
	}
	for i := range 40 {
		dir := fmt.Sprintf("Pictures/Photos {Y}/%02d %s", g.now.Month(), g.now.Month())
		if err := g.sparse(fmt.Sprintf("%s/IMG_%04d.jpg", dir, 9000+i), g.between(3*mB, 8*mB), g.ago(1, 14)); err != nil {
			return err
		}
	}
	for range 60 {
		if err := g.sparse(fmt.Sprintf(".cache/go-build/%x-d", g.rnd.Uint64()), g.between(1*mB, 12*mB), g.ago(1, 18)); err != nil {
			return err
		}
	}
	// The VM's disk grew by 7 to 9 GB.
	vdi := g.path("VirtualBox VMs/Windows 11/Windows 11.vdi")
	fi, err := os.Stat(vdi)
	if err != nil {
		return err
	}
	grown := fi.Size() + g.between(7*gB, 9*gB)
	if err := os.Truncate(vdi, grown); err != nil {
		return err
	}
	g.bytes += grown - fi.Size()
	t := g.ago(1, 2)
	g.noteDir(vdi, t)
	if err := os.Chtimes(vdi, t, t); err != nil {
		return err
	}
	// An old archive was deleted.
	zip := g.path("Downloads/windows-11-dev-vm.zip")
	if fi, err := os.Stat(zip); err == nil {
		g.files--
		g.bytes -= fi.Size()
	}
	if err := os.Remove(zip); err != nil {
		return err
	}
	g.noteDir(zip, g.ago(5, 6))
	return nil
}

// between returns a number in [lo, hi).
func (g *gen) between(lo, hi int64) int64 {
	if hi <= lo {
		return lo
	}
	return lo + g.rnd.Int64N(hi-lo)
}

// ago returns a time between minDays and maxDays before now.
func (g *gen) ago(minDays, maxDays int) time.Time {
	d := minDays
	if maxDays > minDays {
		d += g.rnd.IntN(maxDays - minDays)
	}
	return g.now.Add(-time.Duration(d)*day - time.Duration(g.rnd.IntN(86400))*time.Second)
}

// path returns the full path of rel, with the years put in.
func (g *gen) path(rel string) string {
	return filepath.Join(g.root, filepath.FromSlash(g.years.Replace(rel)))
}

// noteDir remembers that the folder holding path changed at t (the newest
// time wins), for dirTimes.
func (g *gen) noteDir(path string, t time.Time) {
	for dir := filepath.Dir(path); len(dir) >= len(g.root); dir = filepath.Dir(dir) {
		if t.After(g.dirs[dir]) {
			g.dirs[dir] = t
		}
		if dir == g.root {
			break
		}
	}
}

// sparse writes rel with size bytes, modified at t: a random head of
// headLen bytes (seeded: the same on every run), then a hole.
func (g *gen) sparse(rel string, size int64, t time.Time) error {
	head := make([]byte, min(size, headLen))
	for i := range head {
		head[i] = byte(g.rnd.UintN(256))
	}
	return g.write(rel, head, size, t)
}

// write writes rel: data, extended to size (a hole after data), modified at t.
func (g *gen) write(rel string, data []byte, size int64, t time.Time) error {
	path := g.path(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path under the folder given, made by this program
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil && size > int64(len(data)) {
		werr = f.Truncate(size)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	g.files++
	g.bytes += max(size, int64(len(data)))
	g.noteDir(path, t)
	return os.Chtimes(path, t, t)
}

// text writes rel with real, compressible text of about size bytes.
func (g *gen) text(rel string, size int64, t time.Time) error {
	var b strings.Builder
	line := fmt.Sprintf("// %s generated %d\n", filepath.Base(rel), g.rnd.Uint32())
	for int64(b.Len()) < size {
		b.WriteString(line)
	}
	return g.write(rel, []byte(b.String()[:size]), size, t)
}

// copyFile copies src to dst (both relative), modified at t: an exact
// duplicate, for the Duplicates view.
func (g *gen) copyFile(src, dst string, t time.Time) error {
	from := g.path(src)
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	head := make([]byte, min(fi.Size(), headLen))
	f, err := os.Open(from) //nolint:gosec // G304: a file this program just wrote
	if err != nil {
		return err
	}
	_, err = f.Read(head)
	_ = f.Close()
	if err != nil {
		return err
	}
	if fi.Size() > headLen {
		return g.write(dst, head, fi.Size(), t)
	}
	return g.write(dst, head, int64(len(head)), t)
}

func (g *gen) videos() error {
	type video struct {
		name     string
		lo, hi   int64
		min, max int
	}
	list := []video{
		{"Family/Summer at the lake {Y}.mp4", 3 * gB, 5 * gB, 120, 160},
		{"Family/Grandma 90th birthday.mp4", 2 * gB, 3 * gB, 400, 420},
		{"Family/Wedding - full ceremony.mov", 8 * gB, 10 * gB, 1300, 1320},
		{"Family/Wedding - highlights.mp4", 1 * gB, 1*gB + 300*mB, 1290, 1300},
		{"Family/First steps.mov", 600 * mB, 900 * mB, 900, 910},
		{"Travel/Iceland {Y-1}/Ring road day 1.mp4", 2 * gB, 4 * gB, 500, 510},
		{"Travel/Iceland {Y-1}/Ring road day 2.mp4", 2 * gB, 4 * gB, 499, 509},
		{"Travel/Iceland {Y-1}/Glacier hike.mp4", 3 * gB, 5 * gB, 498, 508},
		{"Travel/Iceland {Y-1}/Drone - Skogafoss.mp4", 1 * gB, 2 * gB, 497, 507},
		{"Travel/Japan {Y}/Tokyo night walk.mp4", 4 * gB, 6 * gB, 40, 50},
		{"Travel/Japan {Y}/Kyoto temples.mp4", 3 * gB, 4 * gB, 38, 48},
		{"Travel/Japan {Y}/Shinkansen timelapse.mov", 1 * gB, 2 * gB, 36, 46},
		{"Courses/Go concurrency - part 1.mkv", 700 * mB, 900 * mB, 700, 760},
		{"Courses/Go concurrency - part 2.mkv", 700 * mB, 900 * mB, 700, 760},
		{"Courses/Intro to Blender.mkv", 1 * gB, 2 * gB, 800, 900},
		{"Screen recordings/bug repro - upload crash.webm", 80 * mB, 200 * mB, 50, 60},
		{"Screen recordings/demo for team.webm", 200 * mB, 400 * mB, 20, 30},
		{"Screen recordings/onboarding walkthrough.mp4", 300 * mB, 600 * mB, 200, 260},
		{"Exports/Short film - final.mov", 12 * gB, 14 * gB, 300, 320},
		{"Exports/Short film - draft 3.mov", 11 * gB, 13 * gB, 330, 340},
	}
	for _, v := range list {
		if err := g.sparse("Videos/"+v.name, g.between(v.lo, v.hi), g.ago(v.min, v.max)); err != nil {
			return err
		}
	}
	return nil
}

// photos writes the photo libraries, a folder per year and month, with RAW
// files beside some of the JPEGs in the later years.
func (g *gen) photos() error {
	months := []string{
		"01 January", "02 February", "03 March", "04 April", "05 May", "06 June",
		"07 July", "08 August", "09 September", "10 October", "11 November", "12 December",
	}
	n := 1
	for _, y := range []struct {
		year, perMonth int
		raw            bool
	}{{-5, 10, false}, {-4, 16, false}, {-3, 22, true}, {-2, 34, true}, {-1, 30, true}, {0, 26, false}} {
		for m, month := range months {
			count := y.perMonth/2 + g.rnd.IntN(y.perMonth)
			year := g.now.Year() + y.year
			taken := time.Date(year, time.Month(m+1), 1+g.rnd.IntN(27), 10, 0, 0, 0, time.UTC)
			if taken.After(g.now) {
				break
			}
			age := int(g.now.Sub(taken) / day)
			dir := fmt.Sprintf("Pictures/Photos %d/%s", year, month)
			for range count {
				if err := g.photo(dir, n, y.raw, age); err != nil {
					return err
				}
				n++
			}
		}
	}
	return nil
}

// photo writes photo number n in dir, taken age days ago, and a RAW file
// beside one in four if raw.
func (g *gen) photo(dir string, n int, raw bool, age int) error {
	if err := g.sparse(fmt.Sprintf("%s/IMG_%04d.jpg", dir, n), g.between(2*mB, 7*mB), g.ago(age, age+3)); err != nil {
		return err
	}
	if raw && g.rnd.IntN(4) == 0 {
		return g.sparse(fmt.Sprintf("%s/RAW/IMG_%04d.CR3", dir, n), g.between(24*mB, 32*mB), g.ago(age, age+3))
	}
	return nil
}

// pictures writes screenshots, wallpapers and edits.
func (g *gen) pictures() error {
	for range 60 {
		t := g.ago(10, 360)
		rel := "Pictures/Screenshots/Screenshot from " + t.Format("2006-01-02 15-04-05") + ".png"
		if err := g.sparse(rel, g.between(200*kB, 2*mB), t); err != nil {
			return err
		}
	}
	for i := range 14 {
		rel := fmt.Sprintf("Pictures/Wallpapers/wallpaper-%02d.png", i+1)
		if err := g.sparse(rel, g.between(3*mB, 12*mB), g.ago(600, 1800)); err != nil {
			return err
		}
	}
	for i := range 8 {
		rel := fmt.Sprintf("Pictures/Edits/panorama-%02d.psd", i+1)
		if err := g.sparse(rel, g.between(300*mB, 900*mB), g.ago(200, 900)); err != nil {
			return err
		}
	}
	return nil
}

func (g *gen) music() error {
	artists := []struct {
		name   string
		albums []string
		flac   bool
	}{
		{"The Northern Lanterns", []string{"Harbour Lights", "Paper Satellites"}, true},
		{"Mira Okafor", []string{"Slow Rivers", "Live at the Arcade"}, true},
		{"Glass Orchard", []string{"Seasons", "Undertow", "B-Sides"}, false},
		{"DJ Kestrel", []string{"Night Shift Mixes"}, false},
		{"Quartet Aurora", []string{"Bach - Cello Suites", "Debussy Preludes"}, true},
		{"Low Tide Collective", []string{"Weathervane"}, false},
		{"Juniper & Ash", []string{"Kindling", "Smoke Signals"}, true},
	}
	for _, a := range artists {
		for _, album := range a.albums {
			tracks := 8 + g.rnd.IntN(8)
			age := 100 + g.rnd.IntN(2400)
			for t := 1; t <= tracks; t++ {
				ext, lo, hi := "mp3", 6*mB, 14*mB
				if a.flac {
					ext, lo, hi = "flac", 25*mB, 55*mB
				}
				rel := fmt.Sprintf("Music/%s/%s/%02d Track %02d.%s", a.name, album, t, t, ext)
				if err := g.sparse(rel, g.between(lo, hi), g.ago(age, age+2)); err != nil {
					return err
				}
			}
			if err := g.sparse(fmt.Sprintf("Music/%s/%s/cover.jpg", a.name, album),
				g.between(300*kB, 900*kB), g.ago(age, age+2)); err != nil {
				return err
			}
		}
	}
	for i := range 24 {
		rel := fmt.Sprintf("Music/Podcasts/Tech Weekly/episode-%03d.m4a", 180+i)
		if err := g.sparse(rel, g.between(40*mB, 90*mB), g.ago(i*7, i*7+3)); err != nil {
			return err
		}
	}
	return nil
}

func (g *gen) downloads() error {
	type dl struct {
		name     string
		lo, hi   int64
		min, max int
	}
	list := []dl{
		{"ubuntu-24.04.1-desktop-amd64.iso", 6 * gB, 6*gB + 100*mB, 90, 100},
		{"debian-12.7.0-amd64-netinst.iso", 630 * mB, 640 * mB, 200, 210},
		{"Fedora-Workstation-Live-x86_64-41.iso", 2 * gB, 2*gB + 300*mB, 60, 70},
		{"archlinux-2025.11.01-x86_64.iso", 1 * gB, 1*gB + 200*mB, 50, 55},
		{"windows-11-dev-vm.zip", 20 * gB, 22 * gB, 400, 420},
		{"blender-4.3.0-linux-x64.tar.xz", 300 * mB, 360 * mB, 150, 160},
		{"code_1.96.2_amd64.deb", 100 * mB, 110 * mB, 30, 35},
		{"steam_latest.deb", 4 * mB, 5 * mB, 700, 720},
		{"Obsidian-1.7.7.AppImage", 120 * mB, 130 * mB, 80, 90},
		{"jetbrains-toolbox-2.5.2.tar.gz", 140 * mB, 150 * mB, 120, 130},
		{"android-studio-2024.2.1-linux.tar.gz", 1 * gB, 1*gB + 200*mB, 330, 340},
		{"dataset-nyc-taxi-2023.parquet", 3 * gB, 4 * gB, 250, 260},
		{"node-v22.12.0-linux-x64.tar.xz", 28 * mB, 30 * mB, 40, 45},
		{"Invoice-0412.pdf", 120 * kB, 300 * kB, 230, 240},
		{"boarding-pass.pdf", 80 * kB, 200 * kB, 45, 50},
		{"lease-agreement-signed.pdf", 1 * mB, 3 * mB, 600, 620},
		{"conference-talk-slides.pptx", 20 * mB, 40 * mB, 180, 190},
		{"photos-from-anna.zip", 900 * mB, 1200 * mB, 160, 170},
		{"firmware-router-v3.2.bin", 30 * mB, 40 * mB, 900, 920},
		{"old-phone-backup.tar", 14 * gB, 16 * gB, 1500, 1600},
	}
	for _, d := range list {
		if err := g.sparse("Downloads/"+d.name, g.between(d.lo, d.hi), g.ago(d.min, d.max)); err != nil {
			return err
		}
	}
	return nil
}

// nodeModules writes a node_modules folder of many small, real files.
func (g *gen) nodeModules(dir string, age int) error {
	pkgs := []string{
		"react", "react-dom", "scheduler", "typescript", "vite", "esbuild", "rollup",
		"@babel/core", "@babel/parser", "@babel/traverse", "@types/node", "@types/react", "eslint",
		"prettier", "postcss", "tailwindcss", "lodash", "date-fns", "zod", "axios", "chalk",
		"commander", "semver", "glob", "minimatch", "picomatch", "fast-glob", "debug", "ms",
		"source-map", "terser", "vitest", "jsdom", "undici", "ws", "yaml", "uuid", "nanoid",
	}
	for _, p := range pkgs {
		t := g.ago(age, age+20)
		if err := g.text(dir+"/node_modules/"+p+"/package.json", g.between(600, 3000), t); err != nil {
			return err
		}
		files := 3 + g.rnd.IntN(12)
		for i := range files {
			rel := fmt.Sprintf("%s/node_modules/%s/dist/chunk-%d.js", dir, p, i)
			if err := g.text(rel, g.between(2*kB, 24*kB), t); err != nil {
				return err
			}
		}
	}
	// The big native binaries a node_modules folder usually hides.
	for _, b := range []string{
		"@esbuild/linux-x64/bin/esbuild", "@rollup/rollup-linux-x64-gnu/rollup.node",
		"typescript/lib/typescript.js", "@next/swc-linux-x64-gnu/next-swc.node",
	} {
		if err := g.sparse(dir+"/node_modules/"+b, g.between(9*mB, 130*mB), g.ago(age, age+20)); err != nil {
			return err
		}
	}
	return nil
}

// gitDir writes a .git folder with a pack of size about pack.
func (g *gen) gitDir(dir string, pack int64, age int) error {
	t := g.ago(1, age)
	if err := g.text(dir+"/.git/config", 300, t); err != nil {
		return err
	}
	if err := g.text(dir+"/.git/HEAD", 23, t); err != nil {
		return err
	}
	for i := range 2 + g.rnd.IntN(3) {
		rel := fmt.Sprintf("%s/.git/objects/pack/pack-%040x.pack", dir, g.rnd.Uint64())
		share := pack / int64(i+2)
		if err := g.sparse(rel, g.between(share/2, share), g.ago(age/2, age)); err != nil {
			return err
		}
	}
	for range 20 {
		rel := fmt.Sprintf("%s/.git/objects/%02x/%038x", dir, g.rnd.IntN(256), g.rnd.Uint64())
		if err := g.text(rel, g.between(200, 4*kB), g.ago(1, 30)); err != nil {
			return err
		}
	}
	return nil
}

// sources writes n source files with extension ext under dir/src.
func (g *gen) sources(dir, ext string, n, age int) error {
	names := []string{
		"main", "app", "server", "config", "utils", "routes", "models", "store",
		"api", "auth", "db", "cache", "handlers", "parser", "render", "index", "types", "worker",
	}
	for i := range n {
		rel := fmt.Sprintf("%s/src/%s_%d.%s", dir, names[i%len(names)], i/len(names), ext)
		if err := g.text(rel, g.between(1*kB, 30*kB), g.ago(1, age)); err != nil {
			return err
		}
	}
	return nil
}

// webProjects writes two web projects with node_modules, .git and dist.
func (g *gen) webProjects() error {
	// A web app: node_modules, .git, dist.
	web := "Projects/web-dashboard"
	if err := g.nodeModules(web, 20); err != nil {
		return err
	}
	if err := g.gitDir(web, 400*mB, 400); err != nil {
		return err
	}
	if err := g.sources(web, "tsx", 60, 300); err != nil {
		return err
	}
	for range 6 {
		if err := g.sparse(fmt.Sprintf("%s/dist/assets/index-%08x.js", web, g.rnd.Uint32()),
			g.between(300*kB, 2*mB), g.ago(2, 4)); err != nil {
			return err
		}
	}
	// A second, older one, left alone for a year.
	old := "Projects/portfolio-site"
	if err := g.nodeModules(old, 420); err != nil {
		return err
	}
	if err := g.gitDir(old, 80*mB, 900); err != nil {
		return err
	}
	if err := g.sources(old, "js", 25, 900); err != nil {
		return err
	}
	return nil
}

// codeProjects writes a Rust tool with its target folder and a Go service.
func (g *gen) codeProjects() error {
	rust := "Projects/rust-cli"
	if err := g.sources(rust, "rs", 30, 200); err != nil {
		return err
	}
	if err := g.gitDir(rust, 60*mB, 200); err != nil {
		return err
	}
	for _, sub := range []string{"debug", "release"} {
		for range 40 {
			rel := fmt.Sprintf("%s/target/%s/deps/lib%08x.rlib", rust, sub, g.rnd.Uint32())
			if err := g.sparse(rel, g.between(2*mB, 60*mB), g.ago(3, 30)); err != nil {
				return err
			}
		}
		if err := g.sparse(rust+"/target/"+sub+"/incremental/cache.bin", g.between(1*gB, 3*gB), g.ago(3, 5)); err != nil {
			return err
		}
	}
	// A Go service.
	goSvc := "Projects/go-api-server"
	if err := g.sources(goSvc, "go", 40, 150); err != nil {
		return err
	}
	if err := g.gitDir(goSvc, 120*mB, 500); err != nil {
		return err
	}
	if err := g.sparse(goSvc+"/bin/api-server", 38*mB, g.ago(1, 3)); err != nil {
		return err
	}
	return nil
}

// mlProject writes a machine learning project: datasets and checkpoints.
func (g *gen) mlProject() error {
	ml := "Projects/ml-experiments"
	if err := g.sources(ml, "py", 20, 300); err != nil {
		return err
	}
	for i := range 6 {
		rel := fmt.Sprintf("%s/checkpoints/run-%02d/model-epoch-%02d.pt", ml, i/3+1, (i%3+1)*10)
		if err := g.sparse(rel, g.between(1*gB, 3*gB), g.ago(100+i*5, 110+i*5)); err != nil {
			return err
		}
	}
	for i := range 8 {
		rel := fmt.Sprintf("%s/data/train-%05d-of-00008.parquet", ml, i)
		if err := g.sparse(rel, g.between(600*mB, 900*mB), g.ago(300, 310)); err != nil {
			return err
		}
	}
	for i := range 12 {
		rel := fmt.Sprintf("%s/notebooks/experiment-%02d.ipynb", ml, i+1)
		if err := g.text(rel, g.between(20*kB, 400*kB), g.ago(90, 400)); err != nil {
			return err
		}
	}
	return nil
}

// androidProject writes an Android app with its build folder.
func (g *gen) androidProject() error {
	android := "Projects/android-app"
	if err := g.sources(android, "kt", 35, 700); err != nil {
		return err
	}
	if err := g.gitDir(android, 200*mB, 800); err != nil {
		return err
	}
	for i := range 3 {
		rel := fmt.Sprintf("%s/app/build/outputs/apk/debug/app-debug-%d.apk", android, i+1)
		if err := g.sparse(rel, g.between(40*mB, 70*mB), g.ago(700, 760)); err != nil {
			return err
		}
	}
	if err := g.sparse(android+"/app/build/intermediates/dex/classes.dex", 180*mB, g.ago(700, 760)); err != nil {
		return err
	}
	return nil
}

func (g *gen) documents() error {
	for year := g.now.Year() - 10; year < g.now.Year(); year++ {
		age := int(g.now.Sub(time.Date(year+1, 4, 10, 0, 0, 0, 0, time.UTC)) / day)
		age = max(age, 1)
		for _, n := range []string{"tax-return", "receipts", "payslips"} {
			rel := fmt.Sprintf("Documents/Taxes/%d/%s-%d.pdf", year, n, year)
			if err := g.sparse(rel, g.between(200*kB, 6*mB), g.ago(age, age+20)); err != nil {
				return err
			}
		}
	}
	docs := []struct {
		name     string
		lo, hi   int64
		min, max int
	}{
		{"Work/Quarterly report Q3.docx", 2 * mB, 6 * mB, 60, 70},
		{"Work/Budget {Y}.xlsx", 1 * mB, 3 * mB, 20, 25},
		{"Work/Roadmap.pptx", 30 * mB, 60 * mB, 15, 20},
		{"Work/Architecture overview.pdf", 4 * mB, 9 * mB, 100, 120},
		{"Work/Meeting recordings/all-hands-q3.mp4", 900 * mB, 1400 * mB, 70, 75},
		{"Work/Meeting recordings/design-review.mp4", 500 * mB, 800 * mB, 30, 35},
		{"Thesis/thesis-final.pdf", 18 * mB, 25 * mB, 2400, 2450},
		{"Thesis/thesis-final.tex", 300 * kB, 400 * kB, 2400, 2450},
		{"Thesis/figures.zip", 200 * mB, 300 * mB, 2400, 2450},
		{"Thesis/survey-data.csv", 40 * mB, 80 * mB, 2500, 2600},
		{"Personal/CV.pdf", 200 * kB, 400 * kB, 120, 130},
		{"Personal/passport-scan.pdf", 2 * mB, 4 * mB, 1000, 1100},
		{"Personal/apartment-photos.zip", 300 * mB, 500 * mB, 700, 720},
		{"Manuals/dishwasher.pdf", 3 * mB, 6 * mB, 1800, 1900},
		{"Manuals/camera-user-guide.pdf", 10 * mB, 20 * mB, 1200, 1300},
		{"Books/The Pragmatic Programmer.epub", 4 * mB, 8 * mB, 1500, 1600},
		{"Books/Designing Data-Intensive Applications.pdf", 20 * mB, 30 * mB, 1000, 1050},
	}
	for _, d := range docs {
		if err := g.sparse("Documents/"+d.name, g.between(d.lo, d.hi), g.ago(d.min, d.max)); err != nil {
			return err
		}
	}
	for i := range 40 {
		rel := fmt.Sprintf("Documents/Notes/note-%03d.md", i+1)
		if err := g.text(rel, g.between(500, 12*kB), g.ago(1, 900)); err != nil {
			return err
		}
	}
	return nil
}

func (g *gen) machines() error {
	vms := []struct {
		name     string
		lo, hi   int64
		min, max int
	}{
		{"VirtualBox VMs/Windows 11/Windows 11.vdi", 48 * gB, 56 * gB, 10, 15},
		{"VirtualBox VMs/Windows 11/Snapshots/{8c1f3e2a-5b7d-4e9a-9f10-2c6b7d8e4a31}.vdi", 6 * gB, 9 * gB, 40, 45},
		{"VirtualBox VMs/Ubuntu Server/Ubuntu Server.vdi", 14 * gB, 18 * gB, 200, 220},
		{"VirtualBox VMs/Old XP/Windows XP.vdi", 9 * gB, 11 * gB, 2100, 2200},
	}
	for _, v := range vms {
		if err := g.sparse(v.name, g.between(v.lo, v.hi), g.ago(v.min, v.max)); err != nil {
			return err
		}
	}
	return nil
}

// backups copies files elsewhere: the exact duplicates the Duplicates view finds.
func (g *gen) backups() error {
	var photos []string
	err := filepath.WalkDir(g.path("Pictures/Photos {Y-3}"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jpg") {
			rel, _ := filepath.Rel(g.root, p)
			photos = append(photos, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		return err
	}
	slices.Sort(photos)
	for i, p := range photos {
		if i%4 != 0 {
			continue
		}
		dst := "Backups/old-laptop/Pictures/" + strings.TrimPrefix(p, "Pictures/")
		if err := g.copyFile(p, dst, g.ago(600, 620)); err != nil {
			return err
		}
	}
	for _, c := range [][2]string{
		{"Downloads/debian-12.7.0-amd64-netinst.iso", "Backups/old-laptop/ISOs/debian-12.7.0-amd64-netinst.iso"},
		{"Videos/Family/Wedding - highlights.mp4", "Backups/old-laptop/Videos/Wedding - highlights.mp4"},
		{"Documents/Thesis/thesis-final.pdf", "Backups/old-laptop/Documents/thesis-final (copy).pdf"},
		{"Documents/Personal/apartment-photos.zip", "Backups/old-laptop/Documents/apartment-photos.zip"},
		{"Music/Mira Okafor/Slow Rivers/01 Track 01.flac", "Downloads/01 Track 01.flac"},
	} {
		if err := g.copyFile(c[0], c[1], g.ago(500, 600)); err != nil {
			return err
		}
	}
	return nil
}

func (g *gen) hidden() error {
	// name holds %d (the file's number, from 1) or %x (a hash-like name).
	caches := []struct {
		name     string
		lo, hi   int64
		count    int
		min, max int
	}{
		{".cache/pip/wheels/%x.whl", 2 * mB, 80 * mB, 30, 30, 300},
		{".cache/yarn/v6/npm-%x.tgz", 50 * kB, 3 * mB, 80, 10, 400},
		{".cache/thumbnails/large/%x.png", 20 * kB, 120 * kB, 200, 1, 200},
		{".cache/go-build/%x-d", 100 * kB, 8 * mB, 120, 1, 60},
		{".cache/mozilla/firefox/cache2/entries/%X", 10 * kB, 2 * mB, 120, 1, 20},
		{".local/share/Steam/steamapps/common/Hollow Depths/Content/Paks/pakchunk%d-Linux.pak", 2 * gB, 9 * gB, 4, 80, 100},
		{".local/share/Steam/steamapps/common/Star Freight/StarFreight_Data/sharedassets%d.assets", 3 * gB, 7 * gB, 5, 300, 320},
		{".local/share/Trash/files/old-render-%d.mov", 1 * gB, 3 * gB, 2, 5, 10},
		{".local/share/Trash/files/tmp-export-%d.zip", 100 * mB, 400 * mB, 3, 5, 10},
		{".gradle/caches/modules-2/files-2.1/%x.jar", 200 * kB, 20 * mB, 60, 700, 800},
		{".rustup/toolchains/stable-x86_64-unknown-linux-gnu/lib/librustc_driver-%x.so", 120 * mB, 160 * mB, 1, 60, 70},
		{".npm/_cacache/content-v2/sha512/%x", 10 * kB, 4 * mB, 100, 20, 400},
	}
	for _, c := range caches {
		for i := range c.count {
			name := fmt.Sprintf(c.name, i+1)
			if !strings.Contains(c.name, "%d") {
				name = fmt.Sprintf(c.name, g.rnd.Uint64())
			}
			if err := g.sparse(name, g.between(c.lo, c.hi), g.ago(c.min, c.max)); err != nil {
				return err
			}
		}
	}
	for _, f := range []string{".bashrc", ".profile", ".gitconfig", ".config/Code/User/settings.json"} {
		if err := g.text(f, g.between(200, 4*kB), g.ago(30, 900)); err != nil {
			return err
		}
	}
	return nil
}

// dirTimes gives each folder the time of the newest file in it, deepest
// first (setting a folder's time does not change its parent's).
func (g *gen) dirTimes() error {
	dirs := make([]string, 0, len(g.dirs))
	for d := range g.dirs {
		dirs = append(dirs, d)
	}
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		t := g.dirs[d]
		if err := os.Chtimes(d, t, t); err != nil {
			return err
		}
	}
	return nil
}

package dupes

// Clones. Copies made by cloning (APFS clones: Finder's Duplicate and most
// copies on one volume; reflinks: cp on Btrfs and XFS; ReFS block cloning:
// copies on a Dev Drive) share their data blocks: they are not hard links
// (each is a file of its own, changed on its own), but removing one frees
// nothing while the other stays. Such copies are kept out of the space a
// group would free, and shown as clones.

// cloneInfo is what the filesystem tells about the blocks of a file. key,
// when not 0, names the data: files of one group with the same key share
// all of it (clones of each other). shares is set when the file shares
// blocks with some file, which may be outside the group or only some of
// them (removing it may then free less than its size, or nothing).
type cloneInfo struct {
	key    uint64
	shares bool
}

// cloneSets numbers the sets of files that share all their data: files
// with the same non-zero key, two or more. set[i] is 0 for a file in no
// set; may[i] is set for a file that shares blocks but with no other file
// of the group (it may be a clone of a file outside the group, or a
// partial one).
func cloneSets(infos []cloneInfo) (set []int, may []bool) {
	count := map[uint64]int{}
	for _, c := range infos {
		if c.key != 0 {
			count[c.key]++
		}
	}
	set = make([]int, len(infos))
	may = make([]bool, len(infos))
	num := map[uint64]int{}
	for i, c := range infos {
		switch {
		case c.key != 0 && count[c.key] >= 2:
			if num[c.key] == 0 {
				num[c.key] = len(num) + 1
			}
			set[i] = num[c.key]
		case c.shares:
			may[i] = true
		}
	}
	return set, may
}

// Reclaimable returns what removing all copies but one would free, given
// each copy's clone set (0: none), whether it may share its blocks, and
// its space (size or allocation). A clone set counts once, at its largest
// copy; a copy that may share its blocks with a file outside the set
// counts as freeing nothing. The largest unit is the one kept.
func Reclaimable(sets []int, may []bool, space []int64) int64 {
	var total, largest int64
	bySet := map[int]int64{}
	for i, s := range space {
		switch {
		case sets[i] != 0:
			bySet[sets[i]] = max(bySet[sets[i]], s)
		case may[i]:
		default:
			total += s
			largest = max(largest, s)
		}
	}
	for _, s := range bySet {
		total += s
		largest = max(largest, s)
	}
	return total - largest
}

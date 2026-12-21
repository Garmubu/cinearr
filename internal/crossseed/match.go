// Package crossseed holds the pure parts of the cross-seed: the strict
// comparison of two torrents, the records of the cross-seeds added and of
// the searches made (crossseeds.json), and the pace of the requests to the
// trackers. The matching follows the idea of cross-seed
// (github.com/cross-seed/cross-seed, Apache-2.0), without its code: only
// torrents with exactly the same files are shared, never a partial match.
package crossseed

import (
	"path"
	"sort"
	"strings"

	"cinearr/internal/bt"
)

// File is a file of the source torrent as its client lists it: the path in
// the download folder, the name of the torrent first, with slashes.
type File struct {
	Path string
	Size int64
}

// Result is the comparison of a candidate with the source.
type Result struct {
	OK bool
	// Root is the name of the candidate (its folder, or its single file)
	// when it differs from SourceRoot, that of the source: the data are
	// then shared through hard links named as the candidate expects.
	Root, SourceRoot string
	Reason           string // why the candidate is refused (detailed log)
}

// Renamed reports that the candidate needs hard links.
func (r Result) Renamed() bool { return r.OK && r.Root != r.SourceRoot }

// isPad reports a padding file (BEP 47, or the older names of BitComet).
func isPad(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".pad" || strings.HasPrefix(seg, "_____padding_file") {
			return true
		}
	}
	return false
}

type entry struct {
	rel  string // path without the root
	size int64
}

// split returns the root of the files (the folder, or the single file),
// whether there are several files, and the files without their root, in
// order. Files with different roots: ok is false.
func split(files []File) (root string, multi bool, out []entry, ok bool) {
	for _, f := range files {
		p := strings.Trim(strings.ReplaceAll(f.Path, `\`, "/"), "/")
		if p == "" || isPad(p) {
			continue
		}
		first, rest, nested := strings.Cut(p, "/")
		if len(out) == 0 {
			root, multi = first, nested
		} else if first != root || nested != multi {
			return "", false, nil, false
		}
		out = append(out, entry{path.Clean(rest), f.Size})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return root, multi, out, len(out) > 0
}

// Match compares the candidate m with the files of the source: the same
// number of files, of the same sizes, at the same paths; only the name of
// the torrent (its folder, or its single file) may differ. Padding files
// are left out on both sides. A match only says that the candidate can be
// tried: the client checks every piece before it shares anything.
func Match(source []File, m *bt.Meta) Result {
	cand := make([]File, 0, len(m.Files))
	for _, f := range m.Files {
		if !f.Pad {
			cand = append(cand, File{Path: f.Path, Size: f.Length})
		}
	}
	sRoot, sMulti, s, ok1 := split(source)
	cRoot, cMulti, c, ok2 := split(cand)
	res := Result{Root: cRoot, SourceRoot: sRoot}
	switch {
	case !ok1 || !ok2:
		res.Reason = "no usable file list"
	case sMulti != cMulti:
		res.Reason = "one torrent is a folder, the other a single file"
	case len(s) != len(c):
		res.Reason = "different number of files"
	default:
		for i := range s {
			if s[i] != c[i] {
				res.Reason = "different files: " + c[i].rel
				return res
			}
		}
		res.OK = true
	}
	return res
}

// Size is the total size of the files of a torrent, padding left out.
func Size(files []File) int64 {
	var n int64
	for _, f := range files {
		if !isPad(strings.ReplaceAll(f.Path, `\`, "/")) {
			n += f.Size
		}
	}
	return n
}

// Links lists the hard links that share the data of the source under the
// names of the candidate: for each file, its path from the folder of the
// links and its path from the folder of the source, with slashes.
func Links(source []File, m *bt.Meta) (pairs [][2]string) {
	sRoot, multi, _, _ := split(source)
	for _, f := range m.Files {
		if f.Pad || isPad(f.Path) {
			continue
		}
		if !multi {
			pairs = append(pairs, [2]string{f.Path, sRoot})
			continue
		}
		_, rest, _ := strings.Cut(f.Path, "/")
		pairs = append(pairs, [2]string{f.Path, sRoot + "/" + rest})
	}
	return pairs
}

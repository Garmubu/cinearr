package bt

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Where the files of a torrent go. Two torrents never write in the same file,
// and none writes in a file of the library.

// place chooses the folder of a torrent, once, before its first file is
// written: the download folder, or a folder of its own there when another
// torrent or the library already has a file at that place. The files that are
// all those of the torrent (added again, or the same ones on another site) are
// used where they are. It returns false when the torrent is stopped meanwhile.
func (r *runner) place(m *Meta) bool {
	s, t := r.s, r.t
	s.mu.Lock()
	base, placed := t.savePath, t.placed || t.seedOnly
	s.mu.Unlock()
	if placed {
		return true
	}
	folder := func(n int) string {
		switch n {
		case 0:
			return base
		case 1:
			return filepath.Join(base, ownName(m.Hash))
		}
		return filepath.Join(base, ownName(m.Hash)+"-"+strconv.Itoa(n))
	}
	n := 0
	if anyFile(newStorage(folder(1), m)) {
		n = 1 // added again: its files are in its own folder
	}
	var have bitfield
	for ; s.taken(t, m, folder(n)); n++ {
		if st := newStorage(folder(n), m); sameSizes(st) {
			r.check = true
			r.publish()
			all := complete(st.dir, m, func() bool { return r.ctx.Err() != nil })
			r.check = false
			if r.ctx.Err() != nil {
				return false
			}
			if all {
				have = fullBitfield(m.NumPieces())
				break
			}
		}
	}
	s.mu.Lock()
	t.savePath, t.placed = folder(n), true
	if have != nil {
		t.have, t.checkedAt = have, time.Now()
	}
	s.mu.Unlock()
	if n > 0 {
		s.logf("[bt] %s: another torrent or the library has files of this name, saved in %s", m.Name, folder(n))
	}
	s.save()
	return true
}

// ownName is the name of the folder of a torrent that cannot use the download
// folder itself.
func ownName(hash [20]byte) string {
	return strings.ToLower((&Meta{Hash: hash}).HexHash()[:8])
}

// inOwnFolder reports that place made a folder for the torrent.
func (t *Torrent) inOwnFolder() bool {
	name, _, _ := strings.Cut(filepath.Base(t.savePath), "-")
	return name == ownName(t.hash)
}

// taken reports that a file of t, in dir, would be the one of another torrent
// or of the library, or stand in its way.
func (s *Session) taken(t *Torrent, m *Meta, dir string) bool {
	type placed struct {
		root  string
		files []string
	}
	root := pathKey(filepath.Join(dir, filepath.FromSlash(m.Name)))
	files := filePaths(dir, m)
	s.mu.Lock()
	var others []placed
	for _, o := range s.torrents {
		if o != t && o.meta != nil && (o.placed || o.seedOnly) {
			others = append(others, placed{pathKey(filepath.Join(o.savePath, filepath.FromSlash(o.meta.Name))), filePaths(o.savePath, o.meta)})
		}
	}
	s.mu.Unlock()
	for _, o := range others {
		if o.root == root || (within(root, o.root) || within(o.root, root)) && collide(files, o.files) {
			return true
		}
	}
	// a file already there: one of the library, a hard link (what the import
	// leaves), or a file that the disk knows under two names
	var there []os.FileInfo
	for _, p := range files {
		if fi, err := os.Stat(p); err == nil {
			if hardLinked(p) || s.Protected != nil && s.Protected(p, dir) {
				return true
			}
			there = append(there, fi)
		}
	}
	for _, o := range others {
		for _, p := range o.files {
			if len(there) == 0 {
				return false
			}
			if fi, err := os.Stat(p); err == nil && slices.ContainsFunc(there, func(f os.FileInfo) bool { return os.SameFile(f, fi) }) {
				return true
			}
		}
	}
	return false
}

// filePaths lists the files of a torrent saved in dir.
func filePaths(dir string, m *Meta) []string {
	st := newStorage(dir, m)
	var out []string
	for i, f := range m.Files {
		if p, err := st.path(i); err == nil && !f.Pad {
			out = append(out, p)
		}
	}
	return out
}

// collide reports two files at the same place, or a file where the other
// torrent has a folder.
func collide(a, b []string) bool {
	uses := func(files []string) (all, folders map[string]bool) {
		all, folders = map[string]bool{}, map[string]bool{}
		for _, p := range files {
			p = pathKey(p)
			all[p] = true
			for d := filepath.Dir(p); !folders[d] && d != filepath.Dir(d); d = filepath.Dir(d) {
				folders[d] = true
			}
		}
		return all, folders
	}
	fa, da := uses(a)
	fb, db := uses(b)
	for p := range fa {
		if fb[p] || db[p] {
			return true
		}
	}
	for p := range fb {
		if da[p] {
			return true
		}
	}
	return false
}

// pathKey is a path as its disk compares it, except on the disks that Linux
// borrows from another system (see taken).
func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS != "linux" {
		p = strings.ToLower(p)
	}
	return p
}

// within reports that the path p is in the folder dir.
func within(p, dir string) bool {
	return strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// sameSizes reports that all the files of the torrent are there, with their
// sizes: they may be its own.
func sameSizes(st *storage) bool {
	for i, f := range st.meta.Files {
		if p, err := st.path(i); err == nil && !f.Pad {
			if fi, err := os.Stat(p); err != nil || fi.Size() != f.Length {
				return false
			}
		}
	}
	return true
}

// filesOfOthers are the files of the torrents that download or have
// downloaded, t aside: those that only share files (cross-seed) own none.
func (s *Session) filesOfOthers(t *Torrent) map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, o := range s.torrents {
		if o != t && o.meta != nil && o.placed && !o.seedOnly {
			for _, p := range filePaths(o.savePath, o.meta) {
				out[pathKey(p)] = true
			}
		}
	}
	return out
}

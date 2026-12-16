package bt

import (
	"crypto/sha1"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// storage reads and writes the data of a torrent in its files, in the
// download folder. Only one torrent downloads at a time and its pieces are
// written by a single goroutine, checked before: a file only ever receives
// data that matches its torrent.
type storage struct {
	dir  string
	meta *Meta

	mu    sync.Mutex
	files []*os.File
	rw    []bool // opened for writing
}

var errMissing = errors.New("file missing")

func newStorage(dir string, m *Meta) *storage {
	return &storage{dir: filepath.Clean(dir), meta: m, files: make([]*os.File, len(m.Files)), rw: make([]bool, len(m.Files))}
}

// path returns where file i is written, always inside the download folder.
func (s *storage) path(i int) (string, error) {
	p := filepath.Join(s.dir, filepath.FromSlash(s.meta.Files[i].Path))
	rel, err := filepath.Rel(s.dir, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("file outside the download folder")
	}
	return p, nil
}

// ContentPath is the file (one file) or the folder (several) of the torrent.
func (s *storage) ContentPath() string {
	return filepath.Join(s.dir, filepath.FromSlash(s.meta.Name))
}

func (s *storage) open(i int, write bool) (*os.File, error) {
	if f := s.files[i]; f != nil && (s.rw[i] || !write) {
		return f, nil
	}
	p, err := s.path(i)
	if err != nil {
		return nil, err
	}
	if !write {
		f, err := openFile(p, false)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errMissing
		}
		if err != nil {
			return nil, err
		}
		s.files[i] = f
		return f, nil
	}
	if s.files[i] != nil {
		s.files[i].Close()
		s.files[i] = nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	f, err := openFile(p, true)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err == nil && st.Size() < s.meta.Files[i].Length {
		// sparse: the space is taken as the pieces arrive, and Windows does
		// not fill the file with zeros up to the first piece written far in it
		sparse(f)
		if err := f.Truncate(s.meta.Files[i].Length); err != nil {
			f.Close()
			return nil, err
		}
	}
	s.files[i], s.rw[i] = f, true
	return f, nil
}

// ReadAt reads the span of the torrent data that starts at off.
func (s *storage) ReadAt(p []byte, off int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pos := 0
	for _, r := range s.meta.ranges(off, int64(len(p))) {
		part := p[pos : pos+int(r.length)]
		pos += int(r.length)
		if s.meta.Files[r.file].Pad {
			clear(part)
			continue
		}
		f, err := s.open(r.file, false)
		if err != nil {
			return err
		}
		if n, err := f.ReadAt(part, r.offset); n < len(part) {
			if err == nil || errors.Is(err, io.EOF) {
				return errMissing
			}
			return err
		}
	}
	if pos != len(p) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// WriteAt writes the span of the torrent data that starts at off.
func (s *storage) WriteAt(p []byte, off int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pos := 0
	for _, r := range s.meta.ranges(off, int64(len(p))) {
		part := p[pos : pos+int(r.length)]
		pos += int(r.length)
		if s.meta.Files[r.file].Pad {
			continue
		}
		f, err := s.open(r.file, true)
		if err != nil {
			return err
		}
		if _, err := f.WriteAt(part, r.offset); err != nil {
			return err
		}
	}
	return nil
}

// verify reads piece i and compares it with its hash.
func (s *storage) verify(i int, buf []byte) bool {
	n := s.meta.PieceSize(i)
	if int64(cap(buf)) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	if err := s.ReadAt(buf, int64(i)*s.meta.PieceLength); err != nil {
		return false
	}
	return sha1.Sum(buf) == s.meta.Pieces[i]
}

// finish creates the empty files of the torrent (no piece writes them).
func (s *storage) finish() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.meta.Files {
		if f.Length == 0 && !f.Pad {
			if _, err := s.open(i, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// Close closes the files.
func (s *storage) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.files {
		if f != nil {
			f.Close()
			s.files[i], s.rw[i] = nil, false
		}
	}
}

// remove deletes the files of the torrent, and its folders left empty:
// nothing else of the download folder, and no file keep protects (the
// files of the library).
func (s *storage) remove(keep func(path string) bool) error {
	s.Close()
	var firstErr error
	dirs := map[string]bool{}
	for i, f := range s.meta.Files {
		if f.Pad {
			continue
		}
		p, err := s.path(i)
		if err != nil || keep != nil && keep(p) {
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
		for d := filepath.Dir(p); d != s.dir && strings.HasPrefix(d, s.dir+string(filepath.Separator)); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	// the deepest folders first
	list := make([]string, 0, len(dirs))
	for d := range dirs {
		list = append(list, d)
	}
	for len(list) > 0 {
		deepest := 0
		for i, d := range list {
			if len(d) > len(list[deepest]) {
				deepest = i
			}
		}
		_ = os.Remove(list[deepest]) // only when empty
		list = append(list[:deepest], list[deepest+1:]...)
	}
	return firstErr
}

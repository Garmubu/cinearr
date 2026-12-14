package bt

import (
	"crypto/sha1"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"cinearr/internal/torrent"
)

// MakeTorrent builds the .torrent of a file or a folder (the tests and the
// end-to-end harness seed their own content with it).
func MakeTorrent(path string, pieceLength int64, trackers []string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	type file struct {
		rel  []string
		full string
		size int64
	}
	var files []file
	if st.IsDir() {
		err = filepath.Walk(path, func(p string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(path, p)
			files = append(files, file{strings.Split(filepath.ToSlash(rel), "/"), p, fi.Size()})
			return nil
		})
		if err != nil {
			return nil, err
		}
		sort.Slice(files, func(i, j int) bool { return strings.Join(files[i].rel, "/") < strings.Join(files[j].rel, "/") })
	} else {
		files = []file{{nil, path, st.Size()}}
	}
	if len(files) == 0 {
		return nil, errors.New("nothing to share")
	}
	var pieces []byte
	buf := make([]byte, 0, pieceLength)
	flush := func() {
		sum := sha1.Sum(buf)
		pieces = append(pieces, sum[:]...)
		buf = buf[:0]
	}
	for _, f := range files {
		in, err := os.Open(f.full)
		if err != nil {
			return nil, err
		}
		for {
			n, err := in.Read(buf[len(buf):cap(buf)])
			buf = buf[:len(buf)+n]
			if len(buf) == cap(buf) {
				flush()
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				in.Close()
				return nil, err
			}
		}
		in.Close()
	}
	if len(buf) > 0 {
		flush()
	}
	info := map[string]any{"name": filepath.Base(path), "piece length": pieceLength, "pieces": pieces}
	if st.IsDir() {
		var list []any
		for _, f := range files {
			var parts []any
			for _, p := range f.rel {
				parts = append(parts, p)
			}
			list = append(list, map[string]any{"length": f.size, "path": parts})
		}
		info["files"] = list
	} else {
		info["length"] = st.Size()
	}
	d := map[string]any{"info": info}
	if len(trackers) > 0 {
		d["announce"] = trackers[0]
	}
	return torrent.Encode(d), nil
}

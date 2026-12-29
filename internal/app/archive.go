package app

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwaples/rardecode/v2"

	"cinearr/internal/i18n"
	"cinearr/internal/mediainfo"
	"cinearr/internal/quality"
)

// Releases whose video is in RAR archives. The import reads the archives through
// before it writes anything, then extracts the video and its subtitles straight to
// the library. An archive never gives the name of a file that is written, and its
// links are left out.

const (
	// maxDictionary is the memory that the extraction of a file may take: a
	// video needs far less.
	maxDictionary = 256 << 20
	// maxPackedSubtitles is the size of the subtitles read from the archives of
	// a download, all together.
	maxPackedSubtitles = 64 << 20
	// maxInflation: a video hardly gets smaller in an archive. One that is so
	// many times larger than its archive is made to fill the disk.
	maxInflation = 4
)

// badArchive tells why an archive cannot be extracted as it is: it is not read
// again every five minutes (importLater).
type badArchive string

func (b badArchive) Error() string { return string(b) }

// archiveError is the error of an archive for the user.
func archiveError(archive string, err error) error {
	name := filepath.Base(archive)
	var disk *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, rardecode.ErrUnexpectedArcEnd), errors.Is(err, rardecode.ErrMultiVolume):
		return badArchive(i18n.Tf("a volume of the archive is missing: %s", name))
	case errors.Is(err, rardecode.ErrDictionaryTooLarge):
		return badArchive(i18n.Tf("the archive needs too much memory to be extracted: %s", name))
	case errors.As(err, &disk) && disk.Op == "write":
		return err
	case errors.As(err, &disk):
		return cannotRead(disk.Path, err)
	}
	return badArchive(i18n.Tf("the archive is damaged: %s (%s)", name, strings.TrimPrefix(err.Error(), "rardecode: ")))
}

// errEnough ends readArchive before the end of the archive.
var errEnough = errors.New("enough")

// readArchive gives to fn the files of a RAR archive, named by its first volume,
// one after the other with their content. It returns the size of the archive.
func readArchive(archive string, fn func(f *rardecode.FileHeader, content io.Reader) error) (size int64, err error) {
	defer func() {
		if p := recover(); p != nil { // what a site gives must not stop Cinearr
			err = fmt.Errorf("%v", p)
		}
	}()
	r, err := rardecode.OpenReader(archive, rardecode.MaxDictionarySize(maxDictionary))
	if err != nil {
		return 0, err
	}
	defer r.Close()
	for err == nil {
		var f *rardecode.FileHeader
		if f, err = r.Next(); err == nil {
			err = fn(f, r)
		}
	}
	if !errors.Is(err, io.EOF) && !errors.Is(err, errEnough) {
		return 0, err
	}
	for _, v := range r.Volumes() {
		size += sizeOf(filepath.Join(filepath.Dir(archive), v))
	}
	return size, nil
}

func isLink(f *rardecode.FileHeader) bool {
	return f.LinkType != rardecode.LinkTypeNone || f.Mode()&fs.ModeSymlink != 0
}

// packedPath is the path given to a file of an archive, taken for a folder: its
// names are read as those of the other files. Nothing is there on the disk.
func packedPath(archive, name string) string {
	return archive + string(filepath.Separator) + filepath.FromSlash(name)
}

// scanArchives is scanDownload for a download without video: it reads its RAR
// archives, and writes nothing.
func scanArchives(content string, files []string, sampleMax int64, rejected []string) (videos []video, problem string, err error) {
	opened, next := false, "" // next: a volume that does not open its archive
	for _, archive := range files {
		base := filepath.Base(archive)
		volume, first := quality.RARVolume(base)
		if !first {
			if volume {
				next = archive
			}
			continue
		}
		opened = true
		var found []video
		var total int64
		nested, subtitles := "", false
		size, err := readArchive(archive, func(f *rardecode.FileHeader, r io.Reader) error {
			ext := quality.Extension(f.Name)
			risk, name := quality.FileRisk(f.Name, rejected)
			if f.Encrypted || f.HeaderEncrypted {
				return rardecode.ErrArchiveEncrypted
			}
			if problem = quality.Refusal(risk, name); problem != "" {
				return errEnough
			}
			switch {
			case f.IsDir || isLink(f):
			case risk == "archive":
				nested = name
			case subtitleExts[ext] || ext == ".idx":
				subtitles = true
			case !quality.IsDownloadVideo(f.Name):
			case quality.IsSample(inDownload(content, archive)+"/"+f.Name) && f.UnPackedSize < sampleMax:
			case f.UnKnownSize || f.UnPackedSize <= 0:
				problem = notVideo(name)
				return errEnough
			default:
				if err := mediainfo.CheckStart(r, f.UnPackedSize); errors.Is(err, mediainfo.ErrNotVideo) {
					problem = notVideo(name)
					return errEnough
				} else if err != nil {
					return err
				}
				found = append(found, video{path: packedPath(archive, f.Name), size: f.UnPackedSize, archive: archive, packed: f.Name})
				total += f.UnPackedSize
			}
			return nil
		})
		switch {
		case errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted):
			problem = i18n.Tf("the archive is protected by a password: %s", base)
		case errors.Is(err, rardecode.ErrNoSig):
			problem = i18n.Tf("this file is not an archive: %s", base)
		case err != nil:
			return nil, "", archiveError(archive, err)
		case problem != "":
		case nested != "" && (len(found) > 0 || !subtitles): // subtitles are often packed twice
			problem = i18n.Tf("archive inside the archive: %s", nested)
		case total > maxInflation*size:
			problem = notVideo(path.Base(found[0].packed))
		}
		if problem != "" {
			return nil, problem, nil
		}
		videos = append(videos, found...)
	}
	switch {
	case len(videos) > 0:
		return videos, "", nil
	case !opened:
		return nil, "", archiveError(next, fs.ErrNotExist)
	}
	return nil, i18n.T("no video file found"), nil
}

// extract writes the video v, which is in an archive.
func (v video) extract(w io.Writer) error {
	err := error(rardecode.ErrShortFile)
	_, readErr := readArchive(v.archive, func(f *rardecode.FileHeader, content io.Reader) error {
		if f.Name != v.packed || f.UnPackedSize != v.size || isLink(f) {
			return nil
		}
		var n int64
		if n, err = io.Copy(w, content); err == nil && n != v.size {
			err = rardecode.ErrShortFile
		}
		return errEnough
	})
	if readErr != nil {
		err = readErr
	}
	if err != nil {
		return archiveError(v.archive, err)
	}
	return nil
}

// packedFile is a small file read from an archive.
type packedFile struct {
	archive string
	data    []byte
}

// packedSubtitles reads the subtitles of the RAR archives of a download, by the
// path given to them.
func packedSubtitles(files []string) map[string]packedFile {
	out, left := map[string]packedFile{}, int64(maxPackedSubtitles)
	for _, archive := range files {
		if _, first := quality.RARVolume(filepath.Base(archive)); !first {
			continue
		}
		_, _ = readArchive(archive, func(f *rardecode.FileHeader, content io.Reader) error {
			if !subtitleExts[quality.Extension(f.Name)] || f.IsDir || isLink(f) || f.UnPackedSize > min(maxSubtitleSize, left) {
				return nil
			}
			b, err := io.ReadAll(io.LimitReader(content, maxSubtitleSize))
			if err == nil {
				out[packedPath(archive, f.Name)] = packedFile{archive, b}
				left -= int64(len(b))
			}
			return nil
		})
	}
	return out
}

// withPackedSubtitles adds the subtitles of the archives of a download to its
// files, with their content, when its videos are in archives.
func withPackedSubtitles(files []string, videos []video) ([]string, map[string]packedFile) {
	if videos[0].archive == "" {
		return files, nil
	}
	packed := packedSubtitles(files)
	return slices.Concat(files, slices.Sorted(maps.Keys(packed))), packed
}

// numberedNames are what may carry the number of the episode of a file: its name,
// that of its folder ("S02E05/file.mkv") and, for a file of an archive, those of the
// archive and of its folder.
func numberedNames(p, archive string) []string {
	names := []string{filepath.Base(p), filepath.Base(filepath.Dir(p))}
	if archive != "" {
		names = append(names, filepath.Base(archive), filepath.Base(filepath.Dir(archive)))
	}
	return names
}

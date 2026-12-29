package app

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/mediainfo"
	"cinearr/internal/model"
	"cinearr/internal/quality"
)

// Import of finished downloads into the library (Radarr's
// DownloadedMovieImportService and Sonarr's episode import).

// video is a video file found in a download. One that is in an archive (archive,
// its first volume) has the name packed there, and a path that is not on the disk
// (see packedPath).
type video struct {
	path    string
	size    int64
	archive string
	packed  string
}

// inDownload is the path, with slashes, of a file of the download content, the
// folder of the release included.
func inDownload(content, p string) string {
	rel, err := filepath.Rel(filepath.Dir(content), p)
	if err != nil {
		return filepath.Base(p)
	}
	return filepath.ToSlash(rel)
}

func notVideo(name string) string { return i18n.Tf("this file is not a video: %s", name) }

// locate returns the local path of a finished download, or a message
// explaining why its files cannot be reached.
func (a *App) locate(t dlclient.Torrent) (string, string) {
	client := a.Downloader().Name()
	if t.ContentPath == "" {
		return "", i18n.Tf("%s does not give the location of the files", client)
	}
	content := a.mapPath(t.ContentPath)
	if _, err := os.Stat(content); errors.Is(err, fs.ErrPermission) {
		return "", a.reason(deniedRead(content, err))
	} else if err != nil {
		return "", i18n.Tf("files not found (%s): check the download folder of %s or the path mappings", content, client)
	}
	return content, ""
}

// downloadFiles lists the files of the download t, found at content: a file, or
// all those of a folder, or the ones the client gives when other torrents have
// theirs in the same folder.
func (a *App) downloadFiles(ctx context.Context, t dlclient.Torrent, content string) (files []string, err error) {
	if t.Shared {
		list, err := a.Downloader().Files(ctx, t.Hash)
		for _, f := range list {
			p := filepath.FromSlash(f.Path)
			if _, err := os.Lstat(filepath.Join(content, p)); err == nil && filepath.IsLocal(p) { // not one the user left out
				files = append(files, filepath.Join(content, p))
			}
		}
		if err == nil && len(files) == 0 {
			err = fs.ErrNotExist
		}
		return files, err
	}
	err = filepath.WalkDir(content, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil && d != nil && p != content && strings.ContainsAny(d.Name()[:1], "@."):
			return filepath.SkipDir // added by the system of a NAS (@eaDir)
		case err == nil && !d.IsDir():
			files = append(files, p)
		}
		return err
	})
	return files, err
}

// readDownload finds the download d (t in the torrent client), checks its files
// and lists its videos. problem says why it cannot be imported; refused, that
// the release itself is to blame. An import that was interrupted finds in the
// library the videos that already left the download.
func (a *App) readDownload(ctx context.Context, d model.Download, t dlclient.Torrent, sampleMax int64) (content string, files []string, videos []video, problem string, refused bool) {
	if content, problem = a.locate(t); problem == "" {
		var err error
		if files, err = a.downloadFiles(ctx, t, content); err != nil {
			at := content
			if where := new(fs.PathError); errors.As(err, &where) {
				at = where.Path
			}
			err = cannotRead(at, err)
		} else {
			videos, problem, err = a.scanDownload(ctx, t, content, files, sampleMax)
			refused = problem != ""
			a.importLater(d.Hash, err)
		}
		if err != nil {
			problem = a.reason(err)
		}
	}
	if moved := movedVideos(d); len(moved) > 0 { // the download was checked before they left it
		return content, files, append(videos, moved...), "", false
	}
	return content, files, videos, problem, refused
}

// foreign reports that a file found in the folder of the download t is not one
// of its torrent, whose client gives the list: another torrent has a folder of
// the same name.
func (a *App) foreign(ctx context.Context, t dlclient.Torrent, p string) bool {
	list, err := a.Downloader().Files(ctx, t.Hash)
	return err == nil && len(list) > 0 && !slices.ContainsFunc(list, func(f dlclient.File) bool {
		return strings.EqualFold(path.Base(f.Path), filepath.Base(p))
	})
}

// scanDownload checks the files of the download t, found at content, and lists
// its videos, samples smaller than sampleMax left out. A dangerous or
// executable file, a file whose extension the user refused, a video that is not
// one or the absence of video refuses the release (problem is set); the other
// files are ignored, as before the download (torrent.Inspect). The RAR archives
// are only read when there is no video beside them. A file that cannot be read
// says nothing of the release: it is an error.
func (a *App) scanDownload(ctx context.Context, t dlclient.Torrent, content string, files []string, sampleMax int64) (videos []video, problem string, err error) {
	rejected := a.Store.Settings().RejectedExtensions
	archive, rar := false, false
	for _, f := range files { // the names first: they need no reading
		risk, name := quality.FileRisk(inDownload(content, f), rejected)
		if problem := quality.Refusal(risk, name); problem != "" {
			return nil, problem, nil
		}
		volume, _ := quality.RARVolume(name)
		archive, rar = archive || risk == "archive", rar || volume
	}
	for _, f := range files {
		base := filepath.Base(f)
		if !quality.IsDownloadVideo(base) {
			continue
		}
		fi, err := os.Stat(f)
		if err != nil {
			return nil, "", cannotRead(f, err)
		}
		if quality.IsSample(inDownload(content, f)) && fi.Size() < sampleMax {
			continue
		}
		switch err := mediainfo.CheckVideo(f); {
		case err == nil:
			videos = append(videos, video{path: f, size: fi.Size()})
		case !errors.Is(err, mediainfo.ErrNotVideo):
			return nil, "", cannotRead(f, err)
		case !a.foreign(ctx, t, f): // else a download not complete, perhaps
			return nil, notVideo(base), nil
		}
	}
	switch {
	case len(videos) > 0:
		return videos, "", nil
	case rar:
		return scanArchives(content, files, sampleMax, rejected)
	case archive:
		return nil, i18n.T("the content is an archive to extract (not supported)"), nil
	}
	return nil, i18n.T("no video file found"), nil
}

// unreadable: a disk unplugged, no right to read a file.
func unreadable(err error) error { return i18n.Errorf("the file cannot be read: %w", err) }

// replaceFile carries the subtitles of the previous file of a film or an
// episode over to the new one, then sends the previous file to the
// recycle bin.
func (a *App) replaceFile(old *model.MovieFile, dest string, subs []model.SubtitleFile) []model.SubtitleFile {
	if old == nil || old.Path == dest {
		return subs
	}
	defer a.mine(old.Path)()
	var kept []model.SubtitleFile
	oldBase := strings.TrimSuffix(old.Path, filepath.Ext(old.Path))
	newBase := strings.TrimSuffix(dest, filepath.Ext(dest))
	for _, sub := range subs {
		np := newBase + strings.TrimPrefix(sub.Path, oldBase)
		if os.Rename(sub.Path, np) == nil || !fileExists(sub.Path) && fileExists(np) { // done by an import that was interrupted
			sub.Path = np
			kept = append(kept, sub)
		}
	}
	a.recycle(old.Path)
	return kept
}

// subtitlesAfterImport looks for the subtitles of the film or the episodes
// just imported, one after the other, when they are automatic.
func (a *App) subtitlesAfterImport(refs ...Ref) {
	if !a.Store.Settings().Subtitles.Auto {
		return
	}
	diag.Go("automatic subtitles", func() {
		for _, r := range refs {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if err := a.AutoSubtitles(ctx, r); err != nil {
				a.Log.Printf("automatic subtitles (%s): %v", r, err)
			}
			cancel()
		}
	})
}

func removeIfEmpty(dir string) {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}

// partialExt ends the provisional name of a file being placed in the library:
// the scan of the folders leaves it out.
const partialExt = ".partial"

// place transfers the video v of the download hash of r to dest with the import
// mode of the settings and returns the hash of the torrent still seeding (""
// when the file was moved: the torrent is then removed from the client). A video
// in an archive is extracted: nothing leaves the download. current is the file
// that the library has until now.
func (a *App) place(r Ref, hash string, v video, dest string, current *model.MovieFile) (seeding string, err error) {
	s := a.Store.Settings()
	d, _ := a.download(r, hash)
	p := model.Placement{From: v.path, To: dest, Size: v.size, Archive: v.archive}
	src, mode := v, s.ImportMode
	if at := placedBefore(d, p, current); at != v.path {
		src, mode = video{path: at, size: v.size}, "move"
	}
	if !sameFile(src.path, dest) {
		a.updateDownload(r, hash, func(d *model.Download) {
			d.Extracting = src.archive != ""
			if !slices.Contains(d.Placing, p) {
				d.Placing = append(d.Placing, p)
			}
		})
		if err := a.transfer(src, dest, mode, int64(s.MinFreeSpaceMB)<<20); err != nil {
			removeIfEmpty(filepath.Dir(dest))
			a.importLater(hash, err)
			return "", err
		}
	}
	if s.ImportMode != "move" || v.archive != "" {
		return hash, nil
	}
	if fileExists(v.path) && !sameFile(v.path, dest) { // moved to another disk: a copy
		if err := os.Remove(v.path); err != nil {
			a.Log.Printf("[import] %s is in the library, but could not be deleted from the download: %v", v.path, err)
		}
	}
	return "", nil
}

// placedBefore is where the video of p is now: in the download, or where an
// import of d that was interrupted left it in the library.
func placedBefore(d model.Download, p model.Placement, current *model.MovieFile) string {
	for _, before := range d.Placing {
		if before.From != p.From {
			continue
		}
		if to := movedTo(before); to != "" {
			return to
		}
		dropPartial(before) // a copy starts again...
		if before == p && sizeOf(p.To) == p.Size && (current == nil || current.Path != p.To) {
			return p.To // ...unless it was finished
		}
	}
	return p.From
}

// movedTo is where the video of p was moved, by an import that was interrupted:
// in the library, under its provisional name or its own ("" when it is still in
// the download, which what is in an archive never leaves).
func movedTo(p model.Placement) string {
	if p.Archive != "" || fileExists(p.From) {
		return ""
	}
	for _, to := range []string{p.To + partialExt, p.To} {
		if sizeOf(to) == p.Size {
			return to
		}
	}
	return ""
}

// movedVideos are the videos of the download d that already left it.
func movedVideos(d model.Download) (videos []video) {
	for _, p := range d.Placing {
		if movedTo(p) != "" {
			videos = append(videos, video{path: p.From, size: p.Size})
		}
	}
	return videos
}

// abandon erases what an interrupted import of the download d, which is given up,
// left unfinished in the library. An import that runs ends by itself.
func (a *App) abandon(d model.Download) {
	if a.isImporting(d.Hash) {
		return
	}
	for _, p := range d.Placing {
		done := a.mine(p.To)
		dropPartial(p)
		done()
	}
}

func dropPartial(p model.Placement) {
	if os.Remove(p.To+partialExt) == nil {
		removeIfEmpty(filepath.Dir(p.To))
	}
}

// transfer hardlinks (falling back to copy), copies or moves the video v to dst, or
// extracts it, under a provisional name until it is complete: only then does it
// replace what dst was. A copy must leave minFree bytes free on the destination
// disk; a move to another disk is one, v is still there.
func (a *App) transfer(v video, dst, mode string, minFree int64) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return deniedWrite(filepath.Dir(dst), err)
	}
	src, tmp := v.path, dst+partialExt
	if v.archive != "" {
		mode = "extract"
	}
	if src != tmp {
		_ = os.Remove(tmp) // left by an earlier version
	}
	moved, linked := false, false
	switch mode {
	case "move":
		moved = src == tmp || os.Rename(src, tmp) == nil
	case "copy", "extract":
	default: // a hard link keeps seeding without using twice the space
		linked = os.Link(src, tmp) == nil
	}
	if !moved && !linked {
		if err := copyVideo(v, tmp, minFree); err != nil {
			return err
		}
	}
	err := a.replace(dst, tmp)
	switch {
	case err != nil && moved:
		_ = os.Rename(tmp, src) // when it fails, the next import finds the video there
	case err != nil:
		_ = os.Remove(tmp)
	}
	return err
}

// replace gives the file tmp its name dst, in the same folder. The file that had
// it goes to the recycle bin, and comes back when tmp cannot take its place;
// without a bin, tmp replaces it in one go.
func (a *App) replace(dst, tmp string) error {
	bin := ""
	if fileExists(dst) {
		bin = a.toBin(dst, a.binFor(dst))
	}
	err := os.Rename(tmp, dst)
	if err == nil {
		return nil
	}
	if bin != "" {
		if back := os.Rename(bin, dst); back != nil {
			a.Log.Printf("[import] %s stays in the recycle bin: %v", bin, back)
		}
	}
	return deniedReplace(dst, tmp, err)
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// enoughSpace checks, before a copy, that the destination disk keeps
// minFree bytes once the file is written (Radarr's and Sonarr's free
// space check at import). An unknown free space does not block.
func enoughSpace(dst string, size, minFree int64) error {
	free := freeSpace(filepath.Dir(dst))
	if free <= 0 || free-size >= minFree {
		return nil
	}
	return i18n.Errorf("not enough free space in %s: %s needed plus %s to keep free, %s available",
		filepath.Dir(dst), decision.HumanSize(size), decision.HumanSize(minFree), decision.HumanSize(free))
}

// usableSpace is the free space of a library folder minus the space to
// keep free (0 = unknown, as freeSpace).
func usableSpace(path string, minFreeMB int) int64 {
	free := freeSpace(path)
	if free <= 0 {
		return 0
	}
	return max(free-int64(minFreeMB)<<20, 1)
}

// copyVideo copies the video v to dst, or extracts it from its archive.
func copyVideo(v video, dst string, minFree int64) error {
	read, size := v.extract, v.size
	if v.archive == "" {
		in, err := os.Open(v.path)
		if err != nil {
			return deniedRead(v.path, err)
		}
		defer in.Close()
		if st, err := in.Stat(); err == nil {
			size = st.Size()
		}
		read = func(w io.Writer) error {
			_, err := io.Copy(w, in)
			if where := new(fs.PathError); errors.As(err, &where) && where.Path == v.path {
				err = deniedRead(v.path, err)
			}
			return err
		}
	}
	if err := enoughSpace(dst, size, minFree); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return deniedWrite(dst, err)
	}
	err = read(out)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && v.archive != "" {
		if err = mediainfo.CheckVideo(dst); errors.Is(err, mediainfo.ErrNotVideo) {
			err = errors.New(notVideo(path.Base(v.packed)))
		}
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

package app

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cinearr/internal/model"
)

const (
	inceptionHD = "Inception (2010)/Inception (2010) [Bluray-1080p].mkv" // that of newLibrary
	inceptionUH = "Inception (2010)/Inception (2010) [Bluray-2160p].mkv"
	peaks1      = "Twin Peaks (1990)/Season 02/Twin Peaks - S02E01.mkv" // that of newLibrary
	peaks1HD    = "Twin Peaks (1990)/Season 02/Twin Peaks - S02E01 [Bluray-1080p].mkv"
)

// binLibrary is newLibrary, with what the restoration is tried on.
type binLibrary struct {
	*App
	t             *testing.T
	films, series string
}

func newBinLibrary(t *testing.T) *binLibrary {
	a := newLibrary(t)
	s := a.Store.Settings()
	b := &binLibrary{a, t, s.LibraryPath, s.SeriesPath}
	b.video(b.films, inceptionHD, "film")
	b.video(b.series, peaks1, "episode")
	b.scanLibrary(context.Background())
	return b
}

// video writes a video that says what it is.
func (b *binLibrary) video(root, rel, what string) string {
	p := filepath.Join(root, filepath.FromSlash(rel))
	write(b.t, p, append(slices.Clone(videoStart), what...))
	return p
}

func (b *binLibrary) text(root, rel, what string) string {
	p := filepath.Join(root, filepath.FromSlash(rel))
	write(b.t, p, []byte(what))
	return p
}

// upgrade puts a better version of Inception, or of the first episode, in the library:
// the one that was there goes to the bin, and its subtitles stay.
func (b *binLibrary) upgrade(r Ref, rel, what string) {
	b.t.Helper()
	root := b.films
	if r.isSeries() {
		root = b.series
	}
	p := b.video(root, rel, what)
	old, subs := b.of(r)
	f := fileFor(video{p, sizeOf(p), "", ""})
	subs = b.replaceFile(old, p, subs)
	b.set(r, f, subs)
}

func (b *binLibrary) set(r Ref, f *model.MovieFile, subs []model.SubtitleFile) {
	if r.isSeries() {
		b.Store.UpdateSeries(r.Series, func(x *model.Series) {
			e := x.Episode(r.Season, r.Episode)
			e.File, e.Subtitles, e.Status = f, subs, model.StatusAvailable
		})
		return
	}
	b.Store.UpdateMovie(r.Movie, func(m *model.Movie) { m.File, m.Subtitles, m.Status = f, subs, model.StatusAvailable })
}

func (b *binLibrary) of(r Ref) (*model.MovieFile, []model.SubtitleFile) {
	if r.isSeries() {
		s, _ := b.Store.Series(r.Series)
		if e := s.Episode(r.Season, r.Episode); e != nil {
			return e.File, e.Subtitles
		}
		return nil, nil
	}
	m, _ := b.Store.Movie(r.Movie)
	return m.File, m.Subtitles
}

// tree gives what the two folders hold: the files of the library by their path, those
// of the bins by "bin/" and their path in the day, or in a numbered folder of it.
func (b *binLibrary) tree() map[string]string {
	out := map[string]string{}
	for _, root := range []string{b.films, b.series} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				b.t.Fatal(err)
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if in, ok := strings.CutPrefix(rel, RecycleDir+"/"); ok {
				_, in, _ = strings.Cut(in, "/")
				if n, rest, _ := strings.Cut(in, "/"); copyFolder.MatchString(n) {
					in = rest
				}
				rel = "bin/" + in
			}
			out[rel] = strings.TrimPrefix(string(data), string(videoStart))
			return nil
		})
	}
	return out
}

func (b *binLibrary) want(what string, tree map[string]string) {
	b.t.Helper()
	if got := b.tree(); !maps.Equal(got, tree) {
		b.t.Errorf("%s: %v\nwant %v", what, got, tree)
	}
}

// ids are the items of the bins whose id contains one of the names.
func (b *binLibrary) ids(names ...string) (ids []string) {
	for _, it := range b.RecycleBin().Items {
		if len(names) == 0 || slices.ContainsFunc(names, func(n string) bool { return strings.Contains(it.ID, n) }) {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

func (b *binLibrary) restoreAll(ids, replace []string) RestoreResult {
	b.t.Helper()
	res, err := b.RestoreRecycled(context.Background(), ids, replace)
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

func languagesOf(subs []model.SubtitleFile) (out []string) {
	for _, s := range subs {
		if !fileExists(s.Path) {
			out = append(out, "missing")
		}
		out = append(out, s.Language)
	}
	slices.Sort(out)
	return out
}

var episode1 = EpisodeRef(1920, 2, 1)

// TestRestoreRemoved: a film and a series removed with their files come back to the
// library, with their subtitles.
func TestRestoreRemoved(t *testing.T) {
	b := newBinLibrary(t)
	b.text(b.films, "Inception (2010)/Inception (2010) [Bluray-1080p].fr.srt", "fr")
	b.text(b.films, "Inception (2010)/Subs/English.srt", "en")
	b.text(b.series, "Twin Peaks (1990)/Season 02/Twin Peaks - S02E01.fr.srt", "ep fr")
	b.video(b.series, "Twin Peaks (1990)/Season 02/Twin Peaks - S02E02.mkv", "episode 2")
	b.scanLibrary(context.Background())
	before := b.tree()
	if _, subs := b.of(MovieRef(27205)); !slices.Equal(languagesOf(subs), []string{"en", "fr"}) {
		t.Fatalf("subtitles %+v", subs)
	}
	if err := b.DeleteMovie(context.Background(), 27205, true); err != nil {
		t.Fatal(err)
	}
	if err := b.DeleteSeries(context.Background(), 1920, true); err != nil {
		t.Fatal(err)
	}
	items := b.RecycleBin().Items
	if len(items) != 3 || len(b.Store.Movies())+len(b.Store.AllSeries()) != 0 {
		t.Fatalf("bin %+v", items)
	}
	res := b.restoreAll(b.ids(), nil)
	if res.Restored != 3 || len(res.Failed)+len(res.Conflicts)+len(res.Same)+len(res.Items) != 0 {
		t.Fatalf("result %+v", res)
	}
	b.want("restored", before)
	m, _ := b.Store.Movie(27205)
	if !has(m.File, filepath.Join(b.films, filepath.FromSlash(inceptionHD))) || m.File.QualityName != "Bluray-1080p" || m.Status != model.StatusAvailable ||
		!slices.Equal(languagesOf(m.Subtitles), []string{"en", "fr"}) || m.Added.IsZero() {
		t.Errorf("film %+v", m)
	}
	for n, languages := range map[int][]string{1: {"fr"}, 2: nil} {
		file, subs := b.of(EpisodeRef(1920, 2, n))
		if file == nil || !slices.Equal(languagesOf(subs), languages) {
			t.Errorf("episode %d: %+v %+v", n, file, subs)
		}
	}
	if exists(filepath.Join(b.films, RecycleDir)) || exists(filepath.Join(b.series, RecycleDir)) {
		t.Error("the empty bins are still there")
	}
	if n := slices.IndexFunc(b.Store.History(), func(e model.HistoryEvent) bool { return e.Kind == "restored" && e.TmdbID == 27205 }); n < 0 {
		t.Error("nothing in the history")
	}
	// the library agrees with the disk
	if r := b.scanLibrary(context.Background()); len(r.Added)+r.Linked+len(r.Missing)+r.Subtitles != 0 {
		t.Errorf("the scan found changes: %+v", r)
	}
}

// TestRestoreSwap: when the library has another version, nothing is done without the
// agreement of the user; then the two change places, and may do it again.
func TestRestoreSwap(t *testing.T) {
	for _, c := range []struct {
		name          string
		r             Ref
		old, new, sub string
		sameName      bool
	}{
		{"film", MovieRef(27205), inceptionHD, inceptionUH, "Inception (2010)/Inception (2010) [Bluray-1080p]", false},
		{"episode", episode1, peaks1, peaks1HD, "Twin Peaks (1990)/Season 02/Twin Peaks - S02E01", false},
		{"film of the same name", MovieRef(27205), inceptionHD, inceptionHD, "Inception (2010)/Inception (2010) [Bluray-1080p]", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBinLibrary(t)
			root, first := b.films, "film"
			if c.r.isSeries() {
				root, first = b.series, "episode"
			}
			b.text(root, c.sub+".fr.srt", "fr")
			b.scanLibrary(context.Background())
			rest := b.tree()
			delete(rest, c.old)
			delete(rest, c.sub+".fr.srt")
			with := func(files map[string]string) map[string]string {
				all := maps.Clone(rest)
				maps.Copy(all, files)
				return all
			}
			if c.sameName {
				old, _ := b.of(c.r)
				if err := b.replaceByTest(old.Path, "better"); err != nil {
					t.Fatal(err)
				}
			} else {
				b.upgrade(c.r, c.new, "better")
			}
			newSub := strings.TrimSuffix(c.new, ".mkv") + ".fr.srt"
			upgraded := with(map[string]string{c.new: "better", newSub: "fr", "bin/" + c.old: first})
			b.want("upgraded", upgraded)

			ids := b.ids()
			res := b.restoreAll(ids, nil)
			if len(res.Conflicts) != 1 || res.Restored != 0 || len(res.Failed) != 0 {
				t.Fatalf("result %+v", res)
			}
			x := res.Conflicts[0]
			if x.Binned.ID != ids[0] || x.Binned.Name != filepath.Base(c.old) || len(x.Current) != 1 || x.Current[0].Name != filepath.Base(c.new) ||
				x.Current[0].Size == x.Binned.Size || x.Current[0].Quality == "" || x.Left != "" {
				t.Errorf("conflict %+v", x)
			}
			b.want("not asked", upgraded)
			if file, _ := b.of(c.r); file == nil || filepath.Base(file.Path) != filepath.Base(c.new) {
				t.Errorf("not asked: %+v", file)
			}

			for i, w := range []struct{ here, there, content, binned string }{{c.old, c.new, first, "better"}, {c.new, c.old, "better", first}} {
				ids := b.ids()
				if res := b.restoreAll(ids, ids); res.Restored != 1 || len(res.Failed) != 0 || len(res.Items) != 1 {
					t.Fatalf("%d: result %+v", i, res)
				}
				b.want("swapped", with(map[string]string{w.here: w.content, strings.TrimSuffix(w.here, ".mkv") + ".fr.srt": "fr", "bin/" + w.there: w.binned}))
				file, subs := b.of(c.r)
				if !has(file, filepath.Join(root, filepath.FromSlash(w.here))) || file.Size != sizeOf(file.Path) || !slices.Equal(languagesOf(subs), []string{"fr"}) {
					t.Errorf("%d: %+v %+v", i, file, subs)
				}
			}
			if r := b.scanLibrary(context.Background()); len(r.Added)+r.Linked+len(r.Missing)+r.Subtitles != 0 {
				t.Errorf("the scan found changes: %+v", r)
			}
		})
	}
}

// replaceByTest puts another file in the place of p, as an import of the same name does.
func (b *binLibrary) replaceByTest(p, what string) error {
	write(b.t, p+partialExt, append(slices.Clone(videoStart), what...))
	err := b.replace(p, p+partialExt)
	b.Store.UpdateMovie(27205, func(m *model.Movie) { m.File.Size = sizeOf(p) })
	return err
}

// TestRestoreOwnSubtitles: a version that went to the bin with its subtitles comes back
// with them, and the current one leaves with its own.
func TestRestoreOwnSubtitles(t *testing.T) {
	b := newBinLibrary(t)
	fr := "Inception (2010)/Inception (2010) [Bluray-1080p].fr.srt"
	b.text(b.films, fr, "old fr")
	b.scanLibrary(context.Background())
	if err := b.DeleteMovie(context.Background(), 27205, true); err != nil {
		t.Fatal(err)
	}
	// added again, in the same quality, with another subtitle
	b.video(b.films, inceptionHD, "new film")
	b.text(b.films, "Inception (2010)/Inception (2010) [Bluray-1080p].en.srt", "new en")
	b.scanLibrary(context.Background())
	ids := b.ids()
	if res := b.restoreAll(ids, ids); res.Restored != 1 {
		t.Fatalf("result %+v", res)
	}
	b.want("restored", map[string]string{peaks1: "episode", inceptionHD: "film", fr: "old fr",
		"bin/" + inceptionHD: "new film", "bin/Inception (2010)/Inception (2010) [Bluray-1080p].en.srt": "new en"})
	if _, subs := b.of(MovieRef(27205)); !slices.Equal(languagesOf(subs), []string{"fr"}) {
		t.Errorf("subtitles %+v", subs)
	}
	if items := b.RecycleBin().Items; len(items) != 1 || items[0].Others != 1 {
		t.Errorf("bin %+v", items)
	}
}

// TestRestoreMixed: only the titles that have a file in the library are to be confirmed,
// and restoring the others leaves them alone.
func TestRestoreMixed(t *testing.T) {
	b := newBinLibrary(t)
	matrix, second := "The Matrix (1999)/The Matrix (1999).mkv", "Twin Peaks (1990)/Season 02/Twin Peaks - S02E02.mkv"
	b.video(b.films, matrix, "matrix")
	b.video(b.series, second, "episode 2")
	b.scanLibrary(context.Background())
	if err := b.DeleteMovie(context.Background(), 603, true); err != nil {
		t.Fatal(err)
	}
	b.recycle(filepath.Join(b.series, filepath.FromSlash(second)))
	b.set(EpisodeRef(1920, 2, 2), nil, nil)
	b.upgrade(MovieRef(27205), inceptionUH, "better film")
	b.upgrade(episode1, peaks1HD, "better episode")
	before := b.tree()

	res := b.restoreAll(b.ids(), nil)
	var titles []string
	for _, c := range res.Conflicts {
		titles = append(titles, c.Title)
	}
	slices.Sort(titles)
	if !slices.Equal(titles, []string{"Inception (2010)", "Twin Peaks S02E01"}) || res.Restored != 0 {
		t.Fatalf("result %+v", res)
	}
	b.want("cancelled", before)

	res = b.restoreAll(b.ids("Matrix", "S02E02"), nil)
	if res.Restored != 2 || len(res.Conflicts)+len(res.Failed) != 0 || len(res.Items) != 2 {
		t.Fatalf("result %+v", res)
	}
	b.want("the others", map[string]string{matrix: "matrix", second: "episode 2", inceptionUH: "better film", peaks1HD: "better episode",
		"bin/" + inceptionHD: "film", "bin/" + peaks1: "episode"})
	if file, _ := b.of(MovieRef(603)); file == nil {
		t.Error("the film removed is not back")
	}
	if file, _ := b.of(EpisodeRef(1920, 2, 2)); file == nil {
		t.Error("the episode is not back")
	}
	// one answer for two titles, and one left out
	if res := b.restoreAll(b.ids(), b.ids("Inception")); len(res.Conflicts) != 1 || res.Restored != 0 {
		t.Errorf("result %+v", res)
	}
}

// TestRestoreSame: of two versions of a film or of an episode, one is to be chosen.
func TestRestoreSame(t *testing.T) {
	b := newBinLibrary(t)
	b.upgrade(MovieRef(27205), inceptionUH, "better film")
	b.upgrade(MovieRef(27205), "Inception (2010)/Inception (2010).mkv", "other film")
	b.upgrade(episode1, peaks1HD, "better episode")
	b.upgrade(episode1, "Twin Peaks (1990)/Season 02/Twin Peaks - S02E01-E02.mkv", "two episodes")
	before := b.tree()
	res := b.restoreAll(b.ids(), b.ids())
	if len(res.Same) != 2 || len(res.Same[0].Versions) != 2 || len(res.Same[1].Versions) != 2 || res.Restored != 0 {
		t.Fatalf("result %+v", res)
	}
	b.want("not chosen", before)
	ids := b.ids("Bluray-1080p", "2160p")
	if len(ids) != 3 {
		t.Fatalf("ids %q", ids)
	}
	if res := b.restoreAll(b.ids("2160p", "S02E01 [Bluray"), b.ids()); res.Restored != 2 || len(res.Failed) != 0 {
		t.Errorf("result %+v", res)
	}
}

// TestRestoreDoubleEpisode: the file of two episodes that gives its place to that of one
// of them says so before.
func TestRestoreDoubleEpisode(t *testing.T) {
	b := newBinLibrary(t)
	double := "Twin Peaks (1990)/Season 02/Twin Peaks - S02E01-E02.mkv"
	b.upgrade(episode1, double, "two episodes")
	file, _ := b.of(episode1)
	b.set(EpisodeRef(1920, 2, 2), file, nil)
	res := b.restoreAll(b.ids(), nil)
	if len(res.Conflicts) != 1 || res.Conflicts[0].Left != "S02E02" {
		t.Fatalf("result %+v", res)
	}
	if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 1 {
		t.Fatalf("result %+v", res)
	}
	s, _ := b.Store.Series(1920)
	if one, two := s.Episode(2, 1), s.Episode(2, 2); one.File == nil || one.Status != model.StatusAvailable || two.File != nil || two.Status != "" {
		t.Errorf("episodes %+v %+v", one, two)
	}
	// and back: it holds both, one of which has a file
	if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 1 {
		t.Fatalf("result %+v", res)
	}
	s, _ = b.Store.Series(1920)
	if one, two := s.Episode(2, 1), s.Episode(2, 2); one.File == nil || two.File == nil || one.File.Path != two.File.Path {
		t.Errorf("episodes %+v %+v", one, two)
	}
}

// TestRestoreNames: each file comes back under its own name, also when several of the
// same name went to the bin the same day, by this version or by an older one.
func TestRestoreNames(t *testing.T) {
	b := newBinLibrary(t)
	day := filepath.Join(b.films, RecycleDir, "2026-12-01")
	sday := filepath.Join(b.series, RecycleDir, "2026-12-01")
	for _, rel := range []string{
		// by an older version: the second one is numbered
		"Matrix (1999)/Matrix (1999) [Bluray-1080p].mkv", "Matrix (1999)/Matrix (1999) [Bluray-1080p].fr.srt",
		"Matrix (1999)/Matrix (1999) [Bluray-1080p] (2).mkv", "Matrix (1999)/Matrix (1999) [Bluray-1080p].fr (2).srt",
		// titles with a number of their own
		"Ubu roi (2).mkv", "Ubu roi.mkv", "Heat (2)/Heat (2).mkv", "Heat (2)/Heat (2).fr.srt",
		// this version: under their own names
		".2/Matrix (1999)/Matrix (1999) [Bluray-1080p].mkv", ".2/Matrix (1999)/Matrix (1999) [Bluray-1080p].fr.srt",
	} {
		b.text(day, rel, rel)
	}
	for _, rel := range []string{
		"Twin Peaks (1990)/Season 02/Twin Peaks - S02E01 - Prince (2).mkv", // no other of the name
		"Twin Peaks (1990)/Season 02/Twin Peaks - S02E02 - Two.mkv", "Twin Peaks (1990)/Season 02/Twin Peaks - S02E02 - Two (2).mkv",
		"Show (2001)/Part.mkv", "Show (2001)/Part (2).mkv",
	} {
		b.text(sday, rel, rel)
	}
	got := map[string][]string{}
	for _, it := range b.RecycleBin().Items {
		_, id, _ := strings.Cut(it.ID, "/2026-12-01/")
		for _, f := range it.files {
			got[id] = append(got[id], filepath.ToSlash(f.rel))
		}
	}
	matrix := []string{"Matrix (1999)/Matrix (1999) [Bluray-1080p].mkv", "Matrix (1999)/Matrix (1999) [Bluray-1080p].fr.srt"}
	peaks := "Twin Peaks (1990)/Season 02/Twin Peaks - "
	want := map[string][]string{
		"Matrix (1999)/Matrix (1999) [Bluray-1080p].mkv":     matrix,
		"Matrix (1999)/Matrix (1999) [Bluray-1080p] (2).mkv": matrix,
		".2/Matrix (1999)/Matrix (1999) [Bluray-1080p].mkv":  matrix,
		"Ubu roi (2).mkv":                 {"Ubu roi (2).mkv"},
		"Ubu roi.mkv":                     {"Ubu roi.mkv"},
		"Heat (2)/Heat (2).mkv":           {"Heat (2)/Heat (2).mkv", "Heat (2)/Heat (2).fr.srt"},
		peaks + "S02E01 - Prince (2).mkv": {peaks + "S02E01 - Prince (2).mkv"},
		peaks + "S02E02 - Two.mkv":        {peaks + "S02E02 - Two.mkv"},
		peaks + "S02E02 - Two (2).mkv":    {peaks + "S02E02 - Two.mkv"},
		"Show (2001)/Part.mkv":            {"Show (2001)/Part.mkv"},
		"Show (2001)/Part (2).mkv":        {"Show (2001)/Part (2).mkv"},
	}
	if !maps.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	// two of the same name the same day, with their subtitles
	for _, what := range []string{"one", "two", "three"} {
		p := b.video(b.films, "Gone (2001)/Gone (2001).mkv", what)
		sub := b.text(b.films, "Gone (2001)/Gone (2001).fr.srt", what)
		b.recycle(p, sub)
	}
	n := 0
	for _, it := range b.RecycleBin().Items {
		if it.Folder == "Gone (2001)" && it.Name == "Gone (2001).mkv" && it.Others == 1 {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d items of 3: %+v", n, b.RecycleBin().Items)
	}
}

// TestRestoreNotMoved: when a file cannot take its place, each one stays where it was.
func TestRestoreNotMoved(t *testing.T) {
	b := newBinLibrary(t)
	other := b.video(b.films, "Inception/Inception.2010.1080p.mkv", "other film")
	b.recycle(other)
	remove(t, filepath.Join(b.films, "Inception"))
	b.text(b.films, "Inception", "a file has the name of its folder")
	before := b.tree()
	res := b.restoreAll(b.ids(), b.ids())
	if res.Restored != 0 || len(res.Failed) != 1 || res.Failed[0].Title != "Inception (2010)" || res.Failed[0].Reason == "" {
		t.Fatalf("result %+v", res)
	}
	b.want("refused", before)
	if file, _ := b.of(MovieRef(27205)); !has(file, filepath.Join(b.films, filepath.FromSlash(inceptionHD))) {
		t.Errorf("file %+v", file)
	}

	// a file that the library does not know has its name
	remove(t, filepath.Join(b.films, "Inception"))
	b.video(b.films, "Inception/Inception.2010.1080p.mkv", "of the user")
	before = b.tree()
	if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 0 || len(res.Failed) != 1 {
		t.Fatalf("result %+v", res)
	}
	b.want("name taken", before)

	// a new version is being imported
	b.Store.UpdateMovie(27205, func(m *model.Movie) { m.Status = model.StatusImporting })
	if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 0 || len(res.Failed) != 1 {
		t.Fatalf("result %+v", res)
	}
	b.want("importing", before)
}

// TestRestoreUnknown: without TMDB, or for a film that it does not know, nothing moves.
func TestRestoreUnknown(t *testing.T) {
	b := newBinLibrary(t)
	b.recycle(b.video(b.films, "Home video (2021)/Home video (2021).mkv", "unknown"))
	b.recycle(b.video(b.series, "Twin Peaks (1990)/Season 02/Extra.mkv", "no episode"))
	b.recycle(b.video(b.series, "Alone - S01E01.mkv", "in no folder"))
	before := b.tree()
	if res := b.restoreAll(b.ids(), nil); res.Restored != 0 || len(res.Failed) != 3 {
		t.Errorf("result %+v", res)
	}
	b.want("not known", before)
	if _, err := b.RestoreRecycled(context.Background(), []string{"movies/gone"}, nil); err == nil {
		t.Error("an item that is not in the bin was accepted")
	}
}

// TestRestoreInterrupted: a stop between the two moves leaves both versions in the bin,
// where they are seen, and one of them can be restored.
func TestRestoreInterrupted(t *testing.T) {
	b := newBinLibrary(t)
	b.upgrade(MovieRef(27205), inceptionUH, "better")
	current := filepath.Join(b.films, filepath.FromSlash(inceptionUH))
	if b.toBin(current, b.binFor(current)) == "" { // the first move only
		t.Fatal("not moved")
	}
	b.scanLibrary(context.Background()) // that of the next launch
	if m, _ := b.Store.Movie(27205); m.File != nil || m.Status != model.StatusWanted {
		t.Fatalf("film %+v", m)
	}
	if n := len(b.ids()); n != 2 {
		t.Fatalf("%d versions in the bin", n)
	}
	if res := b.restoreAll(b.ids("2160p"), nil); res.Restored != 1 {
		t.Fatalf("result %+v", res)
	}
	if file, _ := b.of(MovieRef(27205)); !has(file, current) {
		t.Errorf("file %+v", file)
	}
	b.want("restored", map[string]string{peaks1: "episode", inceptionUH: "better", "bin/" + inceptionHD: "film"})
}

// TestRestoreBinDisabled: the current version is deleted, once the other is in its place.
func TestRestoreBinDisabled(t *testing.T) {
	for _, better := range []string{inceptionUH, inceptionHD} {
		b := newBinLibrary(t)
		if better == inceptionHD {
			file, _ := b.of(MovieRef(27205))
			if err := b.replaceByTest(file.Path, "better"); err != nil {
				t.Fatal(err)
			}
		} else {
			b.upgrade(MovieRef(27205), better, "better")
		}
		s := b.Store.Settings()
		s.RecycleDays = 0
		if err := b.Store.SaveSettings(s); err != nil {
			t.Fatal(err)
		}
		if res := b.restoreAll(b.ids(), nil); len(res.Conflicts) != 1 || res.Days != 0 {
			t.Fatalf("result %+v", res)
		}
		if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 1 || len(res.Failed) != 0 {
			t.Fatalf("result %+v", res)
		}
		b.want("restored", map[string]string{peaks1: "episode", inceptionHD: "film"})
	}
}

// TestRestoreStaysInTheLibrary: no link is followed, neither in the bin nor in the library.
func TestRestoreStaysInTheLibrary(t *testing.T) {
	b := newBinLibrary(t)
	outside := t.TempDir()
	matrix := b.video(b.films, "The Matrix (1999)/The Matrix (1999).mkv", "matrix")
	b.recycle(matrix)
	remove(t, filepath.Dir(matrix))
	if err := os.Symlink(outside, filepath.Dir(matrix)); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if res := b.restoreAll(b.ids(), nil); res.Restored != 0 || len(res.Failed) != 1 {
		t.Errorf("through a link of the library: %+v", res)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("written outside the library")
	}
	if n := len(b.ids()); n != 1 {
		t.Errorf("%d items in the bin", n)
	}

	// a link among the files of the bin: listed, never moved nor followed
	secret := filepath.Join(outside, "secret.mkv")
	write(t, secret, videoStart)
	link := filepath.Join(b.films, RecycleDir, time.Now().Format("2006-01-02"), "Ubu roi (1965)", "Ubu roi (1965).mkv")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if res := b.restoreAll(b.ids("Ubu"), nil); res.Restored != 0 || len(res.Failed) != 1 || !exists(link) {
		t.Errorf("a link: %+v", res)
	}
	for _, id := range []string{"movies/../../secret.mkv", secret, "movies/" + secret} {
		if _, err := b.RestoreRecycled(context.Background(), []string{id}, nil); err == nil {
			t.Errorf("%s accepted", id)
		}
	}
}

// TestWatchRestored: the watch of the folders does not read again what comes back.
func TestWatchRestored(t *testing.T) {
	b := newBinLibrary(t)
	b.text(b.films, "Inception (2010)/Inception (2010) [Bluray-1080p].fr.srt", "fr")
	b.scanLibrary(context.Background())
	b.upgrade(MovieRef(27205), inceptionUH, "better film")
	b.upgrade(episode1, peaks1HD, "better episode")
	w := watched(t, b.App, 200*time.Millisecond)
	if res := b.restoreAll(b.ids(), b.ids()); res.Restored != 2 {
		t.Fatalf("result %+v", res)
	}
	time.Sleep(15 * w.second)
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.read) > 0 {
		t.Errorf("read: %q", w.read)
	}
}

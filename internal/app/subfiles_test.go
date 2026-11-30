package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cinearr/internal/model"
)

// srtText is a small subtitle file whose lines are text.
func srtText(lines ...string) []byte {
	var b strings.Builder
	for i, l := range lines {
		b.WriteString(strings.Join([]string{
			string(rune('1' + i)), "00:00:0" + string(rune('1'+i)) + ",000 --> 00:00:0" + string(rune('2'+i)) + ",000", l, "", ""}, "\n"))
	}
	return []byte(b.String())
}

var (
	frenchText = srtText("Je ne sais pas ce que tu veux dire, mais il faut que nous partions avant la nuit.",
		"C'est pour ça qu'il est venu ici avec elle, et nous ne savons pas encore pourquoi.",
		"Tu es sûr que c'est une bonne idée ? Je pense que non, mais on verra bien.")
	englishText = srtText("I don't know what you mean, but we have to leave before the night comes.",
		"That is why he came here with her, and we do not know yet what he wants.",
		"Are you sure this is a good idea? I think it is not, but we will see what happens.")
)

func write(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func rel(t *testing.T, root string, ps []string) []string {
	t.Helper()
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		r, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(r))
	}
	slices.Sort(out)
	return out
}

// The subtitles of a release: next to the video, in a "Subs" folder, and
// for a season pack the files of the right episode only.
func TestReleaseSubtitles(t *testing.T) {
	film := t.TempDir()
	for _, p := range []string{"Film.2010.1080p.mkv", "Film.2010.1080p.fr.srt", "Subs/2_English.srt", "Subs/3_French.SDH.srt",
		"Sample/sample.srt", "notes.txt", "a/b/c/d/e/deep.srt"} {
		touch(t, filepath.Join(film, p))
	}
	got := rel(t, film, releaseSubtitles(film, filepath.Join(film, "Film.2010.1080p.mkv"), 0, 0, true))
	if want := []string{"Film.2010.1080p.fr.srt", "Subs/2_English.srt", "Subs/3_French.SDH.srt"}; !slices.Equal(got, want) {
		t.Errorf("film: %q, want %q", got, want)
	}

	pack := t.TempDir()
	for _, p := range []string{"Show.S01E01.mkv", "Show.S01E02.mkv", "Show.S01E01.fr.srt", "Show.S01E02.fr.srt",
		"Subs/Show.S01E01/2_English.srt", "Subs/Show.S01E02/2_English.srt", "Subs/Show.S01.en.srt"} {
		touch(t, filepath.Join(pack, p))
	}
	got = rel(t, pack, releaseSubtitles(pack, filepath.Join(pack, "Show.S01E02.mkv"), 1, 2, false))
	if want := []string{"Show.S01E02.fr.srt", "Subs/Show.S01E02/2_English.srt"}; !slices.Equal(got, want) {
		t.Errorf("season pack: %q, want %q", got, want)
	}

	// a single file download has no subtitles of its own
	if got := releaseSubtitles(filepath.Join(film, "Film.2010.1080p.mkv"), filepath.Join(film, "Film.2010.1080p.mkv"), 0, 0, true); got != nil {
		t.Errorf("single file: %q", got)
	}
}

// The subtitles of a release are copied next to the imported video, in
// UTF-8, with the language of their name or of their text.
func TestImportReleaseSubtitles(t *testing.T) {
	dl, lib := t.TempDir(), t.TempDir()
	video := filepath.Join(dl, "Film.2010.1080p.mkv")
	dest := filepath.Join(lib, "Film (2010)", "Film (2010).mkv")
	touch(t, dest)
	latin1 := []byte(strings.ReplaceAll(string(frenchText), "ç", "\xe7")) // Windows-1252
	srcs := map[string][]byte{
		"Film.2010.1080p.fr.srt":  frenchText,
		"Subs/2_English.srt":      englishText,
		"Subs/3_English.SDH.srt":  englishText,
		"Subs/track4.srt":         latin1, // no language in the name: read in the text
		"Subs/not-a-subtitle.srt": []byte("<html><body>Not found</body></html>"),
	}
	var paths []string
	for p, b := range srcs {
		write(t, filepath.Join(dl, p), b)
		paths = append(paths, filepath.Join(dl, p))
	}
	slices.Sort(paths)
	have := []model.SubtitleFile{{Path: filepath.Join(lib, "Film (2010)", "Film (2010).de.srt"), Language: "de", Provider: "opensubtitles"}}
	got := importReleaseSubtitles(paths, video, dest, have)

	type sub struct {
		name, lang string
		hi         bool
	}
	var subs []sub
	for _, s := range got {
		subs = append(subs, sub{filepath.Base(s.Path), s.Language, s.HI})
		if s.Language != "de" && s.Provider != "release" {
			t.Errorf("%s: provider %q", s.Path, s.Provider)
		}
	}
	slices.SortFunc(subs, func(a, b sub) int { return strings.Compare(a.name, b.name) })
	want := []sub{
		{"Film (2010).2.fr.srt", "fr", false},
		{"Film (2010).de.srt", "de", false},
		{"Film (2010).en.hi.srt", "en", true},
		{"Film (2010).en.srt", "en", false},
		{"Film (2010).fr.srt", "fr", false},
	}
	if !slices.Equal(subs, want) {
		t.Fatalf("imported %+v, want %+v", subs, want)
	}
	for _, s := range got {
		if s.Language == "fr" {
			b, _ := os.ReadFile(s.Path)
			if !strings.Contains(string(b), "ça") {
				t.Errorf("%s not converted to UTF-8", s.Path)
			}
		}
	}
}

// Subtitles added by hand next to a video: the language comes from the
// name in any form, else from the text; a "Subs" folder counts when the
// folder holds that video only.
func TestSideSubtitles(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Film (2010)", "Film (2010).mkv")
	touch(t, video)
	write(t, filepath.Join(dir, "Film (2010)", "Film (2010).French.srt"), frenchText)
	write(t, filepath.Join(dir, "Film (2010)", "Film (2010).eng.forced.srt"), englishText)
	write(t, filepath.Join(dir, "Film (2010)", "Film (2010).srt"), frenchText)
	write(t, filepath.Join(dir, "Film (2010)", "Film (2010).2.fr.srt"), frenchText)
	write(t, filepath.Join(dir, "Film (2010)", "Subs", "English.srt"), englishText)
	write(t, filepath.Join(dir, "Film (2010)", "Other.fr.srt"), frenchText) // another video's

	got, added := sideSubtitles(video, nil)
	if added != 5 {
		t.Errorf("added = %d", added)
	}
	m := map[string]string{}
	for _, s := range got {
		flag := ""
		if s.Forced {
			flag = "+forced"
		}
		m[filepath.Base(s.Path)] = s.Language + flag
	}
	want := map[string]string{"Film (2010).French.srt": "fr", "Film (2010).eng.forced.srt": "en+forced", "Film (2010).srt": "fr",
		"Film (2010).2.fr.srt": "fr", "English.srt": "en"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s: %q, want %q (all: %v)", k, m[k], v, m)
		}
	}
	if len(m) != len(want) {
		t.Errorf("found %v", m)
	}

	// with two videos in the folder, the "Subs" folder belongs to neither
	touch(t, filepath.Join(dir, "Film (2010)", "Other.mkv"))
	got, _ = sideSubtitles(video, nil)
	for _, s := range got {
		if filepath.Base(s.Path) == "English.srt" {
			t.Error("Subs folder read with two videos")
		}
	}
}

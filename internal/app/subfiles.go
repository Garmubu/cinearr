package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cinearr/internal/mediainfo"
	"cinearr/internal/model"
	"cinearr/internal/parser"
	"cinearr/internal/quality"
	"cinearr/internal/subtitles"
)

// Subtitles that come with a video: the tracks inside it, the files next to
// it, and the files of the release it was imported from.

// readTracks reads the subtitle tracks inside the video of f, once: a file
// that cannot be opened now (a disk asleep) is read again later.
func readTracks(f *model.MovieFile) {
	if f == nil || f.TracksRead {
		return
	}
	ts, err := mediainfo.SubtitleTracks(f.Path)
	if err != nil && !errors.Is(err, mediainfo.ErrFormat) {
		return
	}
	f.Embedded = nil
	for _, t := range ts {
		lang := subtitles.Code(t.Language)
		if lang == "" {
			lang = "und"
		}
		f.Embedded = append(f.Embedded, model.EmbeddedSubtitle{Index: t.Index, Language: lang, Name: t.Name, Codec: t.Codec, HI: t.HI, Forced: t.Forced})
	}
	f.TracksRead = true
}

// maxSubtitleSize is the size above which a file is not a subtitle.
const maxSubtitleSize = 5 << 20

// subtitleFileLanguage gives the language and the flags of a subtitle
// file: from name (the end after the video name, or the name a release
// gave it), else from its text. lang is "und" when unknown.
func subtitleFileLanguage(name string, content func() []byte) (lang string, hi, forced bool) {
	lang, hi, forced = subtitles.FileLanguage(name)
	if lang == "" && content != nil {
		if b := content(); b != nil {
			lang = subtitles.Detect(subtitles.ToUTF8(b))
		}
	}
	if lang == "" {
		lang = "und"
	}
	return lang, hi, forced
}

func readSmall(p string) []byte {
	if st, err := os.Stat(p); err != nil || st.Size() > maxSubtitleSize {
		return nil
	}
	b, _ := os.ReadFile(p)
	return b
}

// subsFolders are the folders where releases keep their subtitles.
var subsFolders = map[string]bool{"subs": true, "sub": true, "subtitles": true, "subtitle": true, "sous-titres": true, "subtitulos": true}

// releaseSubtitles lists, among the files of the download content, the
// subtitles that belong to the video src: next to it with its name, in a
// "Subs" folder (for a season pack, the files or the folder named after the
// episode), or anywhere when the download holds one video (episode < 1 for a
// film). packed are those that come from an archive.
func releaseSubtitles(content string, files []string, packed map[string]packedFile, src string, season, episode int, single bool) []string {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(src), filepath.Ext(src)))
	var out []string
	for _, p := range files {
		name := strings.ToLower(filepath.Base(p))
		if rel, err := filepath.Rel(content, p); err != nil || strings.Count(rel, string(filepath.Separator)) > 4 {
			continue
		}
		if !subtitleExts[filepath.Ext(name)] || strings.Contains(name, "sample") {
			continue
		}
		switch {
		case strings.HasPrefix(name, base+"."):
			out = append(out, p) // named after the video
		case single:
			out = append(out, p) // the only video of the download
		case episode > 0:
			// a season pack: "Subs/<episode>/2_English.srt" or "Show.S01E02.fr.srt"
			for _, n := range numberedNames(p, packed[p].archive) {
				if pe := parser.ParseEpisodeTitle(n); pe != nil && pe.Covers(season, episode) && !pe.FullSeason {
					out = append(out, p)
					break
				}
			}
		}
	}
	return out
}

// importReleaseSubtitles copies the subtitle files of a release (video is
// the video of the download) next to the imported video dest, named
// "<video>[.n].<lang>[.hi|.forced].<ext>" and converted to UTF-8; a file
// that is not a subtitle is left out. packed is the content of those that
// come from an archive.
func importReleaseSubtitles(srcs []string, packed map[string]packedFile, video, dest string, have []model.SubtitleFile) []model.SubtitleFile {
	out := have
	srcBase := strings.ToLower(strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))) + "."
	for _, src := range srcs {
		data := packed[src].data
		if data == nil {
			data = readSmall(src)
		}
		if data == nil {
			continue
		}
		content := subtitles.ToUTF8(data)
		ext, err := subtitles.Check(content, strings.ToLower(filepath.Ext(src)))
		if err != nil {
			continue
		}
		name := filepath.Base(src)
		// the end of "<release>.fr.srt" (a file named after its video)
		if strings.HasPrefix(strings.ToLower(name), srcBase) {
			name = name[len(srcBase)-1:]
		}
		lang, hi, forced := subtitleFileLanguage(name, func() []byte { return content })
		p := uniqueSubtitlePath(dest, lang, hi, forced, ext, content)
		if err := os.WriteFile(p, content, 0o644); err != nil {
			continue
		}
		out = withSubtitle(out, model.SubtitleFile{Path: p, Language: lang, Provider: "release", HI: hi, Forced: forced})
	}
	return out
}

// uniqueSubtitlePath is subtitles.SavePath, numbered when another subtitle than
// content, of the same language and flags, is already there ("Film.2.fr.srt").
func uniqueSubtitlePath(video, lang string, hi, forced bool, ext string, content []byte) string {
	p := subtitles.SavePath(video, lang, hi, forced, ext)
	base := strings.TrimSuffix(video, filepath.Ext(video))
	for n := 2; n < 100; n++ {
		if b, err := os.ReadFile(p); err != nil || bytes.Equal(b, content) {
			return p
		}
		p = subtitles.SavePath(base+"."+strconv.Itoa(n)+filepath.Ext(video), lang, hi, forced, ext)
	}
	return p
}

// onlyVideo reports whether the folder of a video holds no other video
// (a "Subs" folder there belongs to it).
func onlyVideo(videoPath string) bool {
	entries, err := os.ReadDir(filepath.Dir(videoPath))
	if err != nil {
		return false
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && quality.IsMediaExtension(filepath.Ext(e.Name())) && !strings.Contains(strings.ToLower(e.Name()), "sample") {
			n++
		}
	}
	return n == 1
}

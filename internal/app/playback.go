package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"cinearr/internal/decision"
	"cinearr/internal/desktop"
	"cinearr/internal/i18n"
	"cinearr/internal/mediainfo"
	"cinearr/internal/model"
	"cinearr/internal/player"
	"cinearr/internal/quality"
)

// Playback of a film or an episode.

// SubtitleChoice is the subtitle chosen before the launch: Set is false to
// keep the default (every subtitle file, the player picks by language);
// otherwise Index is a subtitle file of the film or episode, or -1 for
// none, and Track a subtitle track inside the video (from 1; 0 for none).
type SubtitleChoice struct {
	Set   bool
	Index int
	Track int
}

// ParseSubtitleChoice reads the "sub" parameter: empty for the default,
// "none", the index of a subtitle file, or "e" and the index of a track
// inside the video ("e0").
func ParseSubtitleChoice(v string) (SubtitleChoice, error) {
	switch v {
	case "":
		return SubtitleChoice{}, nil
	case "none":
		return SubtitleChoice{Set: true, Index: -1}, nil
	}
	if t, ok := strings.CutPrefix(v, "e"); ok {
		i, err := strconv.Atoi(t)
		if err != nil || i < 0 {
			return SubtitleChoice{}, i18n.New("subtitle not found")
		}
		return SubtitleChoice{Set: true, Index: -1, Track: i + 1}, nil
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 {
		return SubtitleChoice{}, i18n.New("subtitle not found")
	}
	return SubtitleChoice{Set: true, Index: i}, nil
}

// Play opens a film or an episode (or the file being downloaded) in the
// chosen player.
func (a *App) Play(r Ref, whileDownloading bool, choice SubtitleChoice, with string) error {
	md, err := a.media(r)
	if err != nil {
		return err
	}
	file, live := "", false
	switch {
	case md.file != nil && !whileDownloading:
		file = md.file.Path
	case md.hash != "":
		if !md.checked { // the files may still be refused
			return errNotReady()
		}
		if md.archived {
			return i18n.New("the video is in an archive: it can be played once it is imported")
		}
		live = true
		videos, err := a.liveVideos(md.hash)
		if err != nil {
			return err
		}
		if r.isSeries() {
			s, _ := a.Store.Series(r.Series)
			file = episodeFile(videos, s, model.EpisodeKey{Season: r.Season, Episode: r.Episode})
		} else {
			file = largestVideo(videos)
		}
		if file == "" {
			return errNotReady()
		}
	}
	if err := a.launch(md, file, live, choice, with); err != nil {
		return err
	}
	a.recordFor(r, "played", "Playing %s", md.name)
	return nil
}

// errNotReady: too little of a download has arrived to play it.
func errNotReady() error { return i18n.New("the download is not ready to be played yet") }

// MediaFile is the path of the video of a film or an episode in the library.
func (a *App) MediaFile(r Ref) (string, error) {
	md, err := a.media(r)
	if err != nil {
		return "", err
	}
	if md.file == nil || md.file.Path == "" {
		return "", i18n.New("no file in the library")
	}
	return md.file.Path, nil
}

func subtitlePaths(subs []model.SubtitleFile) []string {
	out := make([]string, 0, len(subs))
	for _, s := range subs {
		out = append(out, s.Path)
	}
	return out
}

// liveVideos lists the videos of a torrent being downloaded, those that have
// started to arrive.
func (a *App) liveVideos(hash string) ([]video, error) {
	dc, ctx := a.Downloader(), context.Background()
	ts, err := dc.Torrents(ctx, []string{hash})
	if err != nil || len(ts) == 0 {
		return nil, i18n.Errorf("download not found in %s", dc.Name())
	}
	content := a.mapPath(ts[0].ContentPath)
	files, _ := a.downloadFiles(ctx, ts[0], content)
	return videosIn(content, files), nil
}

// PlayerError: the Cinearr player did not start; Other is an installed
// player to offer instead ("" when there is none).
type PlayerError struct{ Other string }

func (e *PlayerError) Error() string {
	if e.Other == "" {
		return i18n.T("The Cinearr player could not start. Install another player in Settings › Player.")
	}
	return i18n.T("The Cinearr player could not start.")
}

// Player is the program of the player chosen in the settings.
func (a *App) Player() (string, error) {
	p := a.Store.Settings().Player
	return player.Find(player.Automatic(p.Kind, p.Path, p.Bundled), p.Path, a.Store.Dir())
}

// launch starts the player with the settings (audio and subtitle
// languages, full screen, resume) and the subtitle chosen by the user, if
// any (it only applies to the subtitles of the library: not to a live file,
// one being downloaded). with is a player to use instead of the one of the
// settings.
func (a *App) launch(md media, file string, live bool, choice SubtitleChoice, with string) error {
	if file == "" {
		return i18n.New("no file to play")
	}
	if _, err := os.Stat(file); err != nil {
		if live {
			return errNotReady()
		}
		return i18n.Errorf("file not found: %s", file)
	}
	if err := playable(file, live); err != nil {
		return err
	}
	st := a.Store.Settings()
	exe, err := a.Player()
	if with != "" {
		exe, err = player.Find(with, "", a.Store.Dir())
	}
	if err != nil {
		return err
	}
	if live {
		md.file, md.subtitles = nil, nil
	}
	subs, tracks := subtitlePaths(md.subtitles), 0
	if md.file != nil {
		tracks = len(md.file.Embedded)
	}
	o := player.Options{
		Title: md.player, Subtitles: subs, Fullscreen: st.Player.Fullscreen, AudioLang: st.Player.AudioLang,
		SubLang: strings.Join(st.Subtitles.Languages, ","), Resume: st.Player.Resume, DataDir: a.Store.Dir(), ExtraArgs: st.Player.ExtraArgs,
	}
	if choice.Set {
		if choice.Index >= len(subs) || choice.Track > tracks {
			return i18n.New("subtitle not found")
		}
		o.ChooseSubtitle, o.Track = true, choice.Track
		if choice.Index >= 0 {
			o.Subtitle = subs[choice.Index]
		}
	}
	var named map[string]playedSub
	if player.Family(exe) == player.Cinearr {
		named, o.Tracks = playedSubs(md)
		if o.Search = "yes"; live {
			o.Search = "live"
		}
	}
	started, err := player.Play(exe, file, o)
	if errors.Is(err, player.ErrNotStarted) {
		a.Log.Printf("[player] %v", err)
		return &PlayerError{Other: player.Other(a.Store.Dir())}
	}
	if err != nil {
		return err
	}
	// started by a click of the user: its window comes to the front
	desktop.BringToFront(started.Pid)
	if started.Link != nil {
		a.follow(&playing{a: a, ref: md.ref, video: file, live: live, subs: named, delays: map[string]float64{}}, started.Link)
	}
	return nil
}

// playable checks that a file is a video before any player opens it: a player
// reads what a file holds, whatever its name. The disc images of the library
// are left to the players that open them.
func playable(file string, live bool) error {
	err := mediainfo.CheckVideo(file)
	switch {
	case err == nil || !live && mediainfo.IsDisc(file):
		return nil
	case live && errors.Is(err, mediainfo.ErrNoStart):
		return errNotReady()
	case errors.Is(err, mediainfo.ErrNotVideo):
		return i18n.New("This file is not a video.")
	}
	return unreadable(err)
}

// unfinished are the ends the torrent clients add to the name of a file they
// have not completed.
var unfinished = regexp.MustCompile(`(?i)\.(!qb|!ut|part)$`)

// videosIn lists the videos among the files of the download content.
func videosIn(content string, files []string) []video {
	var out []video
	for _, f := range files {
		name := filepath.Base(f)
		if f == content {
			name = unfinished.ReplaceAllString(name, "")
		}
		if !quality.IsDownloadVideo(name) {
			continue
		}
		if fi, err := os.Stat(f); err == nil {
			out = append(out, video{path: f, size: fi.Size()})
		}
	}
	return out
}

// largestVideo returns the main video of a download.
func largestVideo(videos []video) string {
	best := video{}
	for _, v := range videos {
		if v.size > best.size {
			best = v
		}
	}
	return best.path
}

// episodeFile finds the video of one episode in a download (the largest
// video when no file is named after the episode).
func episodeFile(videos []video, s model.Series, k model.EpisodeKey) string {
	for _, v := range videos {
		if pe := decision.ReadEpisode(filepath.Base(v.path), s, k); pe != nil && pe.Covers(k.Season, k.Episode) && !pe.FullSeason {
			return v.path
		}
	}
	return largestVideo(videos)
}

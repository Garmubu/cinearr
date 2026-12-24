package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"strconv"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/model"
	"cinearr/internal/player"
	"cinearr/internal/player/mpvipc"
	"cinearr/internal/subtitles"
)

// While the Cinearr player is open, Cinearr stays connected to it
// (mpvipc) and keeps what the user sets there. The script of the player
// (cinearr-ui.lua) sends messages that start with "cinearr"; it names the
// subtitles by the ids it was given, never by a path. When Cinearr closes
// first, the player goes on alone.

// playing is a film or an episode open in the Cinearr player.
type playing struct {
	a     *App
	ref   Ref
	video string
	live  bool // being downloaded: not in the library yet
	conn  *mpvipc.Conn
	subs  map[string]playedSub // by id
	// delays set and not saved yet: a key held down changes one many times
	// a second
	delays map[string]float64
	// search of subtitles (playing_search.go): its work is done aside, and
	// its result comes back to the loop of follow
	search searchState
	found  []subtitles.Candidate
	busy   bool
	back   chan func()

	viewing viewing // watched.go
}

// playedSub is a subtitle of the player: a file, or a track inside the
// video (from 1).
type playedSub struct {
	path  string
	track int
}

const (
	saveDelaysAfter = 500 * time.Millisecond
	maxDelay        = 24 * 60 * 60 // seconds
)

// playedSubs names the subtitles of a film or an episode for the player,
// with the delays kept.
func playedSubs(md media) (map[string]playedSub, []player.Track) {
	subs, tracks := map[string]playedSub{}, []player.Track(nil)
	add := func(s playedSub, d model.SubtitleDelay) {
		t := player.Track{ID: strconv.Itoa(len(subs) + 1), Path: s.path, Number: s.track}
		if d.Seconds != 0 && d.Of == delayMark(md.file.Path, s.path) {
			t.Delay = d.Seconds
		}
		subs[t.ID] = s
		tracks = append(tracks, t)
	}
	if md.file == nil {
		return subs, nil
	}
	for _, s := range md.subtitles {
		add(playedSub{path: s.Path}, s.Delay)
	}
	for i, e := range md.file.Embedded {
		add(playedSub{track: i + 1}, e.Delay)
	}
	return subs, tracks
}

// delayMark tells what a delay was set on: the video, by its size, and the
// text of a subtitle file ("" for a track inside the video). A delay with
// another mark is not worth anything any more.
func delayMark(video, subtitle string) string {
	st, err := os.Stat(video)
	if err != nil {
		return ""
	}
	mark := strconv.FormatInt(st.Size(), 10)
	if subtitle != "" {
		sum := sha256.Sum256(readSmall(subtitle))
		mark += "-" + hex.EncodeToString(sum[:8])
	}
	return mark
}

// follow keeps what is set in the player, until it closes.
func (a *App) follow(p *playing, link <-chan *mpvipc.Conn) {
	diag.Go("player", func() {
		if p.conn = <-link; p.conn == nil {
			return
		}
		a.mu.Lock()
		a.playings[p] = true
		a.following.Add(1)
		a.mu.Unlock()
		defer a.following.Done()
		defer func() {
			_ = p.conn.Close()
			p.saveDelays()
			a.mu.Lock()
			delete(a.playings, p)
			a.mu.Unlock()
		}()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel() // the search under way ends with the player
		p.back = make(chan func())
		p.startViewing()
		defer p.keepPlayed()
		look := time.NewTicker(lookEvery)
		defer look.Stop()
		save := time.NewTimer(time.Hour)
		defer save.Stop()
		for {
			select {
			case e, open := <-p.conn.Events():
				if !open {
					return
				}
				if e.Event == "client-message" && len(e.Args) > 1 && e.Args[0] == "cinearr" {
					p.message(ctx, e.Args[1], e.Args[2:])
					if len(p.delays) > 0 {
						save.Reset(saveDelaysAfter)
					}
				}
			case now := <-look.C:
				p.look(ctx, now)
			case fn := <-p.back:
				fn()
			case <-save.C:
				p.saveDelays()
			}
		}
	})
}

// stopFollowing leaves the players open and saves what was set there.
func (a *App) stopFollowing() {
	a.mu.Lock()
	for p := range a.playings {
		go p.conn.Close()
	}
	a.mu.Unlock()
	done := make(chan struct{})
	go func() { a.following.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

// message is what the script of the player says. Anything else than the
// messages below is ignored.
func (p *playing) message(ctx context.Context, kind string, args []string) {
	switch {
	case kind == "delay" && len(args) == 2: // id, seconds
		v, err := strconv.ParseFloat(args[1], 64)
		if _, known := p.subs[args[0]]; known && err == nil && math.Abs(v) <= maxDelay {
			p.delays[args[0]] = math.Round(v*1000) / 1000
		}
	case kind == "search" && len(args) == 0:
		p.searchSubtitles(ctx)
	case kind == "pick" && len(args) == 1: // number of a result, from 1
		if n, err := strconv.Atoi(args[0]); err == nil {
			p.pickSubtitle(ctx, n)
		}
	}
}

func (p *playing) saveDelays() {
	for id, v := range p.delays {
		p.a.keepDelay(p.ref, p.video, p.subs[id], v)
	}
	clear(p.delays)
}

// keepDelay keeps the delay of a subtitle; 0 forgets it.
func (a *App) keepDelay(r Ref, video string, s playedSub, seconds float64) {
	var d model.SubtitleDelay
	if seconds != 0 {
		d = model.SubtitleDelay{Seconds: seconds, Of: delayMark(video, s.path)}
	}
	set := func(f *model.MovieFile, subs []model.SubtitleFile) {
		if f == nil || f.Path != video {
			return // replaced since the start of the playback
		}
		if s.track > 0 {
			if s.track <= len(f.Embedded) {
				f.Embedded[s.track-1].Delay = d
			}
			return
		}
		for i := range subs {
			if subs[i].Path == s.path {
				subs[i].Delay = d
			}
		}
	}
	if !r.isSeries() {
		a.Store.UpdateMovie(r.Movie, func(m *model.Movie) { set(m.File, m.Subtitles) })
		return
	}
	// a file can hold several episodes
	a.Store.UpdateSeries(r.Series, func(x *model.Series) {
		for e := range x.AllEpisodes() {
			set(e.File, e.Subtitles)
		}
	})
}

// forgetDelays drops the delays set on a video or a subtitle replaced since,
// and tells whether there were some.
func forgetDelays(f *model.MovieFile, subs []model.SubtitleFile) bool {
	n := 0
	check := func(d *model.SubtitleDelay, path string) {
		if d.Of != "" && d.Of != delayMark(f.Path, path) {
			*d = model.SubtitleDelay{}
			n++
		}
	}
	for i := range subs {
		check(&subs[i].Delay, subs[i].Path)
	}
	for i := range f.Embedded {
		check(&f.Embedded[i].Delay, "")
	}
	return n > 0
}

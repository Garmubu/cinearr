package app

import (
	"context"
	"path/filepath"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
)

// Films and episodes watched: marked by hand, or once most of the film was
// really played in the Cinearr player or on a television. Nothing else depends
// on the mark: no file, download or sharing is touched because of it.

// SetWatched marks a film or an episode as watched, or as not watched.
func (a *App) SetWatched(r Ref, on bool) error {
	if !r.isSeries() {
		if _, ok := a.Store.UpdateMovie(r.Movie, func(m *model.Movie) { m.SetWatched(on) }); !ok {
			return i18n.New("film not found")
		}
		return nil
	}
	found := false
	_, ok := a.Store.UpdateSeries(r.Series, func(x *model.Series) {
		if e := x.Episode(r.Season, r.Episode); e != nil {
			e.SetWatched(on)
			found = true
		}
	})
	switch {
	case !ok:
		return i18n.New("series not found")
	case !found:
		return i18n.New("episode not found")
	}
	return nil
}

// SetSeasonWatched marks the episodes of a season, those not aired yet left
// out.
func (a *App) SetSeasonWatched(id, season int, on bool) error {
	found := false
	now := time.Now()
	_, ok := a.Store.UpdateSeries(id, func(x *model.Series) {
		s := x.SeasonByNumber(season)
		if s == nil {
			return
		}
		found = true
		for i := range s.Episodes {
			if e := &s.Episodes[i]; !on || e.File != nil || e.Aired(now) {
				e.SetWatched(on)
			}
		}
	})
	switch {
	case !ok:
		return i18n.New("series not found")
	case !found:
		return i18n.New("season not found")
	}
	return nil
}

// ---------------------------------------------------------------------------
// In the Cinearr player and on a television (cast.go)

const (
	// watchedAt is the part of the film after which it is watched: the rest
	// is the credits.
	watchedAt = .9
	// minPlayed is what must really have been played, in seconds: going
	// straight to the end is not watching. A short film needs a quarter.
	minPlayed = 3 * 60
)

// lookEvery is how often the position is read; tests change it.
var lookEvery = time.Second

// viewing measures what is really played, without the jumps.
type viewing struct {
	done   bool    // watched already, or marked during this playback
	played float64 // seconds, those of the playbacks before included
	pos    float64 // last position
	at     time.Time
}

// see takes a position; it reports whether the film is watched. duration is
// 0 when it is not known: a film is then never watched.
func (v *viewing) see(now time.Time, pos, duration, speed float64) bool {
	if !v.at.IsZero() {
		// more than the time elapsed is a jump
		if d := pos - v.pos; d > 0 && d <= now.Sub(v.at).Seconds()*speed*1.25+.5 {
			v.played += d
		}
	}
	v.pos, v.at = pos, now
	return duration > 0 && pos >= duration*watchedAt && v.played >= min(minPlayed, duration/4)
}

func (p *playing) startViewing() {
	if v, ok := p.a.viewingOf(p.ref); ok {
		p.viewing.done, p.viewing.played = !v.Watched.IsZero(), float64(v.Played)
	}
}

func (a *App) viewingOf(r Ref) (model.Viewing, bool) {
	if !r.isSeries() {
		m, ok := a.Store.Movie(r.Movie)
		return m.Viewing, ok
	}
	if s, ok := a.Store.Series(r.Series); ok {
		if e := s.Episode(r.Season, r.Episode); e != nil {
			return e.Viewing, true
		}
	}
	return model.Viewing{}, false
}

// look reads the position from time to time.
func (p *playing) look(ctx context.Context, now time.Time) {
	if p.viewing.done || p.a.Store.Settings().Player.NoAutoWatched {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var pos, duration float64
	speed := 1.0
	if p.conn.Get(ctx, "time-pos", &pos) != nil {
		return // not loaded yet
	}
	_ = p.conn.Get(ctx, "duration", &duration)
	_ = p.conn.Get(ctx, "speed", &speed)
	p.reached(now, pos, duration, speed)
}

// reached takes a position of the playback, and marks what is watched.
func (p *playing) reached(now time.Time, pos, duration, speed float64) {
	if !p.viewing.done && !p.a.Store.Settings().Player.NoAutoWatched && p.viewing.see(now, pos, duration, speed) {
		p.viewing.done = true // once: the user may take the mark away
		p.eachPlayed(func(v *model.Viewing) { v.SetWatched(true) })
	}
}

// keepPlayed keeps what was played for the next playback, when the film was
// not finished.
func (p *playing) keepPlayed() {
	if n := int(p.viewing.played); !p.viewing.done && n > 0 && !p.a.Store.Settings().Player.NoAutoWatched {
		p.eachPlayed(func(v *model.Viewing) {
			if v.Watched.IsZero() {
				v.Played = n
			}
		})
	}
}

// eachPlayed changes the film, or every episode the file being played holds.
func (p *playing) eachPlayed(fn func(*model.Viewing)) {
	if !p.ref.isSeries() {
		p.a.Store.UpdateMovie(p.ref.Movie, func(m *model.Movie) { fn(&m.Viewing) })
		return
	}
	var name *parser.ParsedEpisode
	if p.live {
		name = parser.ParseEpisodeTitle(filepath.Base(p.video)) // not in the library yet
	}
	p.a.Store.UpdateSeries(p.ref.Series, func(x *model.Series) {
		for e := range x.AllEpisodes() {
			switch {
			case e.Season == p.ref.Season && e.Number == p.ref.Episode,
				!p.live && e.File != nil && e.File.Path == p.video,
				name != nil && !name.FullSeason && name.Covers(e.Season, e.Number):
				fn(&e.Viewing)
			}
		}
	})
}

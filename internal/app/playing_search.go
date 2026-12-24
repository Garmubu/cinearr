package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/player"
	"cinearr/internal/subtitles"
)

// Search of subtitles during the film, asked by the menu of the Cinearr
// player. The script can only ask for a search, or for the result number n:
// the providers, their keys and the paths stay here.

// searchState is what the menu shows; the script only knows the texts.
type searchState struct {
	State string       `json:"state"`           // searching, results, downloading, added
	Items []searchItem `json:"items"`           // in the order of the page of the film
	Notes []string     `json:"notes,omitempty"` // providers that did not answer
	Error string       `json:"error,omitempty"`
	Index int          `json:"index,omitempty"` // result downloaded, from 1
}

type searchItem struct {
	Title string `json:"title"`
	Hint  string `json:"hint"`
}

// errPlayedGone: the film was replaced or removed since the player opened.
func errPlayedGone() error { return i18n.New("the video being played is no longer in the library") }

// aside does some work outside of the loop of follow, then gives its result
// to the loop. One at a time: a request made meanwhile is ignored.
func (p *playing) aside(ctx context.Context, state searchState, work func(ctx context.Context) func()) {
	p.busy = true
	p.show(ctx, state)
	diag.Go("subtitles of the player", func() {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		done := work(ctx)
		select {
		case p.back <- func() { p.busy = false; done() }:
		case <-p.conn.Done():
		}
	})
}

// show gives the state of the search to the menu.
func (p *playing) show(ctx context.Context, s searchState) {
	p.search = s
	b, _ := json.Marshal(s)
	p.command(ctx, "script-message-to", "cinearr_ui", "search", string(b))
}

func (p *playing) command(ctx context.Context, args ...any) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := p.conn.Command(ctx, args...); err != nil && ctx.Err() == nil {
		p.a.Log.Printf("[player] %v: %v", args[0], err)
	}
}

// inLibrary checks that the video being played is still the one of the
// library: the subtitles are searched for it, and saved next to it.
func (p *playing) inLibrary() error {
	md, err := p.a.media(p.ref)
	if err != nil || p.live || md.file == nil || md.file.Path != p.video {
		return errPlayedGone()
	}
	return nil
}

func (p *playing) searchSubtitles(ctx context.Context) {
	if p.live {
		return
	}
	if p.busy {
		p.show(ctx, p.search) // the menu waits for an answer
		return
	}
	p.aside(ctx, searchState{State: "searching", Items: []searchItem{}}, func(work context.Context) func() {
		var cands []subtitles.Candidate
		var notes []string
		err := p.inLibrary()
		if err == nil {
			cands, notes, err = p.a.SearchSubtitles(work, p.ref)
		}
		return func() {
			s := searchState{State: "results", Items: make([]searchItem, 0, len(cands))}
			p.found = cands
			for _, c := range cands {
				s.Items = append(s.Items, itemOf(c))
			}
			for _, n := range notes {
				s.Notes = append(s.Notes, sentence(n))
			}
			if err != nil {
				s.Error = sentence(err.Error())
			}
			p.show(ctx, s)
		}
	})
}

func itemOf(c subtitles.Candidate) searchItem {
	lang := player.LanguageName(c.Language)
	if lang == "" {
		lang = strings.ToUpper(c.Language)
	}
	hints := []string{c.Provider, fmt.Sprintf("%d %%", c.Percent)}
	if c.Forced {
		hints = append(hints, i18n.T("forced"))
	}
	if c.HI {
		hints = append(hints, i18n.T("HI"))
	}
	title := lang
	if r := strings.Join(strings.Fields(c.Release), " "); r != "" {
		title += " · " + r
	}
	return searchItem{Title: title, Hint: strings.Join(hints, " · ")}
}

// sentence is an error message as the interface shows it: with a capital
// (cap in core.js), and nothing secret.
func sentence(s string) string {
	r := []rune(diag.RedactText(strings.TrimSpace(s)))
	if len(r) > 1 && unicode.IsLower(r[0]) && !unicode.IsUpper(r[1]) {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// pickSubtitle downloads the result n, saves it next to the video as the
// page of the film does, and shows it in the player.
func (p *playing) pickSubtitle(ctx context.Context, n int) {
	if p.busy || p.live || n < 1 || n > len(p.found) {
		if p.search.State != "" {
			p.show(ctx, p.search)
		}
		return
	}
	s := p.search
	s.State, s.Index, s.Error = "downloading", n, ""
	c := p.found[n-1]
	p.aside(ctx, s, func(work context.Context) func() {
		path, lang := "", ""
		err := p.inLibrary()
		if err == nil {
			sf, e := p.a.downloadSubtitle(work, p.ref, c)
			path, lang, err = sf.Path, sf.Language, e
		}
		return func() {
			s.State = "added"
			if err != nil {
				s.State, s.Index, s.Error = "results", 0, sentence(err.Error())
			} else {
				p.addSubtitle(ctx, path, lang)
			}
			p.show(ctx, s)
		}
	})
}

// addSubtitle selects a subtitle file just saved; it takes the place of the
// one of the same name, if the player had it.
func (p *playing) addSubtitle(ctx context.Context, path, lang string) {
	id := ""
	for k, s := range p.subs {
		if s.path == path {
			id = k
			delete(p.delays, k)
		}
	}
	if id == "" {
		id = strconv.Itoa(len(p.subs) + 1)
		p.subs[id] = playedSub{path: path}
	}
	short, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var list []struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
		File string `json:"external-filename"`
	}
	_ = p.conn.Get(short, "track-list", &list)
	for _, t := range slices.Backward(list) {
		if t.Type == "sub" && t.File != "" && filepath.Clean(t.File) == filepath.Clean(path) {
			p.command(ctx, "sub-remove", t.ID)
		}
	}
	b, _ := json.Marshal(player.Track{ID: id, Path: path})
	p.command(ctx, "script-message-to", "cinearr_ui", "subtitle", string(b))
	p.command(ctx, "sub-add", path, "select", "", lang)
	p.command(ctx, "set_property", "sub-visibility", true)
}

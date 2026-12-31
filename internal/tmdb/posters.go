package tmdb

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Posters are shown in the original language of the film or series, not
// in the language of the interface: TMDB returns the localised poster
// (translated title) with the language of the pages, so the poster is
// taken from the images of the title. Titles, summaries and genres stay in
// the language of the interface.

type imageList struct {
	Posters []struct {
		FilePath string  `json:"file_path"`
		Language *string `json:"iso_639_1"` // null: poster without text
		Votes    float64 `json:"vote_average"`
		Count    int     `json:"vote_count"`
	} `json:"posters"`
}

// posterTTL is how long a poster is kept before TMDB is asked again: they
// rarely change.
const posterTTL = 7 * 24 * time.Hour

// maxPostersKept is the most posters remembered: a genre has thousands of
// titles.
const maxPostersKept = 20000

// poster is the poster chosen for a title.
type poster struct {
	Path string    `json:"path"` // "": TMDB has none in the original language, nor without text
	At   time.Time `json:"at"`
}

// posterMemo remembers the poster chosen for each title. Those of the
// Discover page are also kept in its file (discover.go).
type posterMemo struct {
	mu    sync.Mutex
	m     map[string]poster
	asked map[string]*posterCall // being asked to TMDB
}

// posterCall is a poster being asked: the others who want it wait for done.
type posterCall struct {
	done chan struct{}
	err  error
	left bool // the one who asked has gone away before the answer
}

// get returns the poster of a title, however old.
func (p *posterMemo) get(k string) (poster, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.m[k]
	return v, ok
}

// put remembers a poster, unless a more recent one is known.
func (p *posterMemo) put(k string, v poster) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil || len(p.m) > maxPostersKept {
		p.m = map[string]poster{}
	}
	if !p.m[k].At.After(v.At) {
		p.m[k] = v
	}
}

// find returns the poster of a title, asked with ask when it is not known or
// too old. Several requests for the same title at the same time make one.
// When TMDB does not answer, an old poster is better than none.
func (p *posterMemo) find(ctx context.Context, k string, ask func() (string, error)) (string, error) {
	for {
		p.mu.Lock()
		known, ok := p.m[k]
		if ok && time.Since(known.At) < posterTTL {
			p.mu.Unlock()
			return known.Path, nil
		}
		call := p.asked[k]
		if call == nil {
			call = &posterCall{done: make(chan struct{})}
			if p.asked == nil {
				p.asked = map[string]*posterCall{}
			}
			p.asked[k] = call
			p.mu.Unlock()
			path, err := ask()
			if err == nil {
				p.put(k, poster{path, time.Now()})
			}
			p.mu.Lock()
			delete(p.asked, k)
			p.mu.Unlock()
			call.err, call.left = err, ctx.Err() != nil
			close(call.done)
			if err != nil && ok {
				return known.Path, nil
			}
			return path, err
		}
		p.mu.Unlock()
		select {
		case <-call.done:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if call.err != nil && !call.left {
			if ok {
				return known.Path, nil
			}
			return "", call.err
		}
	}
}

var posters posterMemo

func posterKey(tv bool, id int) string { return kindOf(tv) + ":" + strconv.Itoa(id) }

func kindOf(tv bool) string {
	if tv {
		return "tv"
	}
	return "movie"
}

// interfaceLanguage is the ISO 639-1 code of the language of the pages
// ("fr" for "fr-FR").
func (c *Client) interfaceLanguage() string {
	l, _, _ := strings.Cut(c.language, "-")
	return strings.ToLower(l)
}

// OriginalPoster returns the poster of a film (tv false) or a series in its
// original language (ISO 639-1), else a poster without text, else current.
// When the original language is the one of the pages, current is already
// the right poster.
func (c *Client) OriginalPoster(ctx context.Context, tv bool, id int, original, current string) string {
	if c.localPoster(original) {
		return current
	}
	if p, err := c.LookupOriginalPoster(ctx, tv, id, original); err == nil && p != "" {
		return p
	}
	return current
}

// localPoster reports whether the poster TMDB gives with the pages is
// already the right one for a title of this original language.
func (c *Client) localPoster(original string) bool {
	return original == "" || strings.EqualFold(original, c.interfaceLanguage())
}

// Poster returns the poster to show for a title of a list, without any
// request; known is false when TMDB must be asked first (OriginalPoster),
// path being then the one to show if it cannot answer.
func (c *Client) Poster(tv bool, s Summary) (path string, known bool) {
	if c.localPoster(s.OriginalLanguage) {
		return s.PosterPath, true
	}
	p, known := posters.get(posterKey(tv, s.ID))
	return cmp.Or(p.Path, s.PosterPath), known
}

// LookupOriginalPoster returns the best poster of a title in its original
// language, else one without text, or "" when TMDB has neither.
func (c *Client) LookupOriginalPoster(ctx context.Context, tv bool, id int, original string) (string, error) {
	original = strings.ToLower(strings.TrimSpace(original))
	if id == 0 || original == "" || !c.Configured() {
		return "", nil
	}
	return posters.find(ctx, posterKey(tv, id), func() (string, error) { return c.askPoster(ctx, tv, id, original) })
}

func (c *Client) askPoster(ctx context.Context, tv bool, id int, original string) (string, error) {
	var imgs imageList
	q := url.Values{"language": {original}, "include_image_language": {original + ",null"}}
	if err := c.read(ctx, "/"+kindOf(tv)+"/"+strconv.Itoa(id)+"/images", q, &imgs, false); err != nil {
		return "", err // not remembered: tried again next time
	}
	best, bestScore := "", -1.0
	for _, p := range imgs.Posters {
		score := p.Votes + float64(p.Count)/1000
		switch {
		case p.Language != nil && strings.EqualFold(*p.Language, original):
			score += 100 // the original language first
		case p.Language == nil:
			// a poster without text comes next
		default:
			continue
		}
		if p.FilePath != "" && score > bestScore {
			best, bestScore = p.FilePath, score
		}
	}
	return best, nil
}

// OriginalPosters sets the poster of every film or series of a list to its
// original-language poster, a few requests at a time.
func (c *Client) OriginalPosters(ctx context.Context, tv bool, list []Summary) {
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i := range list {
		s := &list[i]
		if c.localPoster(s.OriginalLanguage) {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			s.PosterPath = c.OriginalPoster(ctx, tv, s.ID, s.OriginalLanguage, s.PosterPath)
		}()
	}
	wg.Wait()
}

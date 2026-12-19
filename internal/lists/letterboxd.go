package lists

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"cinearr/internal/i18n"
)

// letterboxdBase is the site, for a user name given alone (a variable for
// the tests).
var letterboxdBase = "https://letterboxd.com"

// letterboxdPages is the most pages read from one list (28 to 100 films a
// page).
const letterboxdPages = 50

var (
	// the films of a page: the poster grid carries the film's slug
	lbSlug = regexp.MustCompile(`data-(?:target|item|film|details)-link="/film/([^/"]+)/"|data-(?:film|item)-slug="([^"/]+)"`)
	// the film page tells its TMDB id and kind on <body>
	lbTmdb     = regexp.MustCompile(`data-tmdb-id="(\d+)"`)
	lbTmdbType = regexp.MustCompile(`data-tmdb-type="(movie|tv)"`)
	lbTitle    = regexp.MustCompile(`<meta property="og:title" content="([^"]*)"`)
	lbUser     = regexp.MustCompile(`^[A-Za-z0-9_]{2,40}$`)
)

// letterboxdURL turns what the user entered into the site and the path of
// the list: a user name alone gives the watchlist.
func letterboxdURL(s string) (string, string, error) {
	s = strings.TrimSpace(s)
	if lbUser.MatchString(s) {
		return letterboxdBase, "/" + strings.ToLower(s) + "/watchlist/", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		return "", "", i18n.Errorf("invalid Letterboxd address: %s", s)
	}
	p := strings.TrimSuffix(u.Path, "/")
	// a page number given in the address: the list starts at its first page
	if i := strings.LastIndex(p, "/page/"); i >= 0 {
		if _, err := strconv.Atoi(p[i+len("/page/"):]); err == nil {
			p = p[:i]
		}
	}
	if strings.HasPrefix(p, "/film/") {
		return "", "", i18n.New("this address points to a film, not a list: enter the address of a watchlist or a list")
	}
	return u.Scheme + "://" + u.Host, p + "/", nil
}

// fetchLetterboxd reads the pages of a Letterboxd watchlist or list, then
// the page of each film for its TMDB id (kept in Memo).
func fetchLetterboxd(ctx context.Context, s map[string]string, env Env) ([]Item, error) {
	base, path, err := letterboxdURL(s["url"])
	if err != nil {
		return nil, err
	}
	head := map[string]string{"User-Agent": browserAgent, "Accept": "text/html"}
	var slugs []string
	seen := map[string]bool{}
	for page := 1; page <= letterboxdPages; page++ {
		u := base + path
		if page > 1 {
			u += "page/" + strconv.Itoa(page) + "/"
		}
		body, _, err := get(ctx, env, u, head)
		if err != nil {
			if page > 1 && isNotFound(err) {
				break
			}
			return nil, err
		}
		n := 0
		for _, m := range lbSlug.FindAllStringSubmatch(string(body), -1) {
			slug := m[1] + m[2]
			if !seen[slug] {
				seen[slug] = true
				slugs = append(slugs, slug)
				n++
			}
		}
		if n == 0 || env.Quick || len(slugs) >= MaxItems {
			break
		}
	}
	if env.Quick {
		if len(slugs) == 0 {
			return nil, i18n.New("no film found at this address: check that the list is public")
		}
		return []Item{{Media: Movie, Title: slugs[0]}}, nil
	}

	// the film pages, four at a time; those already read come from Memo
	items := make([]Item, len(slugs))
	var mu sync.Mutex
	var firstErr error
	work := make(chan int)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				slug := slugs[i]
				mu.Lock()
				known, ok := env.Memo["letterboxd:"+slug]
				mu.Unlock()
				if it, ok2 := parseKey(known); ok && ok2 {
					items[i] = it
					continue
				}
				it, err := letterboxdFilm(ctx, env, base, slug, head)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
				}
				if it.TmdbID > 0 {
					env.Memo["letterboxd:"+slug] = it.Key()
				}
				mu.Unlock()
				items[i] = it
			}
		}()
	}
	for i := range slugs {
		if ctx.Err() != nil {
			break
		}
		work <- i
	}
	close(work)
	wg.Wait()
	out := items[:0]
	for _, it := range items {
		if identity(it) != "" {
			out = append(out, it)
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	if len(slugs) == 0 {
		return nil, i18n.New("no film found at this address: check that the list is public")
	}
	return out, nil
}

// letterboxdFilm reads the TMDB id of a film on its Letterboxd page; when
// the page has none, the title and the year.
func letterboxdFilm(ctx context.Context, env Env, base, slug string, head map[string]string) (Item, error) {
	body, _, err := get(ctx, env, base+"/film/"+url.PathEscape(slug)+"/", head)
	if err != nil {
		return Item{}, err
	}
	page := string(body)
	it := Item{Media: Movie}
	if m := lbTmdbType.FindStringSubmatch(page); m != nil {
		it.Media = m[1]
	}
	if m := lbTmdb.FindStringSubmatch(page); m != nil {
		it.TmdbID, _ = strconv.Atoi(m[1])
		return it, nil
	}
	if m := tmdbURL.FindStringSubmatch(page); m != nil {
		it.Media = m[1]
		it.TmdbID, _ = strconv.Atoi(m[2])
		return it, nil
	}
	if m := imdbID.FindString(page); m != "" {
		it.ImdbID = m
		return it, nil
	}
	if m := lbTitle.FindStringSubmatch(page); m != nil {
		it.Title, it.Year = splitTitle(html.UnescapeString(m[1]))
		return it, nil
	}
	it.Title = strings.ReplaceAll(slug, "-", " ")
	return it, nil
}

// parseKey reads a key written by Item.Key.
func parseKey(k string) (Item, bool) {
	media, id, ok := strings.Cut(k, ":")
	n, err := strconv.Atoi(id)
	if !ok || err != nil || n <= 0 || (media != Movie && media != TV) {
		return Item{}, false
	}
	return Item{Media: media, TmdbID: n}, true
}

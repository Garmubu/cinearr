package tmdb

import (
	"cmp"
	"context"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cinearr/internal/i18n"
)

// People: the search by name and the titles of a person, by job.

// PersonSummary is a person in a list.
type PersonSummary struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	ProfilePath string   `json:"profile_path"`
	Department  string   `json:"department"` // of the main job, as TMDB names it
	KnownFor    []string `json:"knownFor"`   // titles, to tell two people of the same name apart
}

// knownTitles is the most titles given with a person of a list.
const knownTitles = 3

type personItem struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	ProfilePath string   `json:"profile_path"`
	Department  string   `json:"known_for_department"`
	Adult       bool     `json:"adult"`
	KnownFor    []credit `json:"known_for"`
}

// SearchPeople returns a page of the people whose name matches query, without
// those that must not be shown: how many of them were removed, and whether more
// pages exist.
func (c *Client) SearchPeople(ctx context.Context, query string, pageNum int) (list []PersonSummary, hidden int, more bool, err error) {
	pageNum = max(pageNum, 1)
	if pageNum > 500 { // TMDB limit
		return nil, 0, false, nil
	}
	q := url.Values{"query": {query}, "include_adult": {strconv.FormatBool(c.adult)}}
	if pageNum > 1 {
		q.Set("page", strconv.Itoa(pageNum))
	}
	var p struct {
		Results    []personItem `json:"results"`
		TotalPages int          `json:"total_pages"`
	}
	if err := c.get(ctx, "/search/person", q, &p); err != nil {
		return nil, 0, false, err
	}
	for _, x := range p.Results {
		if x.Adult && !c.adult {
			hidden++
			continue
		}
		s := PersonSummary{ID: x.ID, Name: x.Name, ProfilePath: x.ProfilePath, Department: x.Department, KnownFor: []string{}}
		for _, k := range x.KnownFor {
			k.unify()
			if k.Title != "" && c.Shows(k.Summary) && !k.onPlateau() && !slices.Contains(s.KnownFor, k.Title) && len(s.KnownFor) < knownTitles {
				s.KnownFor = append(s.KnownFor, k.Title)
			}
		}
		list = append(list, s)
	}
	return list, hidden, pageNum < p.TotalPages, nil
}

// credit is a title of a person: a film or a series, with the job.
type credit struct {
	Summary
	Media        string `json:"media_type"` // movie or tv
	Name         string `json:"name"`       // of a series
	OriginalName string `json:"original_name"`
	FirstAirDate string `json:"first_air_date"`
	Genres       []int  `json:"genre_ids"`
	Character    string `json:"character"`
	Job          string `json:"job"`
	Department   string `json:"department"`
	Episodes     int    `json:"episode_count"`
}

// unify gives a series the fields of a film, as tvSummary.summary does.
func (k *credit) unify() {
	if k.Media == "tv" {
		k.Title, k.OriginalTitle, k.ReleaseDate = k.Name, k.OriginalName, k.FirstAirDate
	}
	k.fill()
}

const (
	genreNews        = 10763
	genreTalk        = 10767
	genreDocumentary = 99
)

// onPlateau reports whether the title is a talk show or a news programme.
func (k *credit) onPlateau() bool {
	return k.Media == "tv" && (slices.Contains(k.Genres, genreTalk) || slices.Contains(k.Genres, genreNews))
}

var (
	asSelf = regexp.MustCompile(`(?i)^(self|himself|herself|themsel(f|ves))\b`)
	asHost = regexp.MustCompile(`(?i)\b(co-?)?(host|presenter|anchor|narrator)\b`)
)

// fewEpisodes is the most episodes of a series in which a person is only a guest.
const fewEpisodes = 3

// guest reports whether an actor is only invited in a programme: a talk show, the
// news, a few episodes of another series as themselves. There are too many of them
// among the titles of a known person.
func (k *credit) guest() bool {
	switch {
	case k.Media != "tv" || asHost.MatchString(k.Character):
		return false
	case asSelf.MatchString(k.Character):
		return k.onPlateau() || k.Episodes <= fewEpisodes && !slices.Contains(k.Genres, genreDocumentary)
	}
	return k.onPlateau() && (k.Character == "" || k.Episodes <= fewEpisodes)
}

// Filmography is a person with their titles, by trade: that they are known for
// first.
type Filmography struct {
	ID          int
	Name        string
	ProfilePath string
	Trades      []Trade
}

// Trade is what a person did in films and series, the best known first.
type Trade struct {
	Key   string
	Works []Work
}

// Work is a title of a person, once for each trade.
type Work struct {
	Summary
	TV    bool
	Roles []string // characters, or jobs as TMDB names them
}

// tradeDef is a trade, or a part of one.
type tradeDef struct {
	key, label string
	department string   // of TMDB
	jobs       []string // only these ones of the department
}

// The trades, in the order of the page of a person after that they are known for.
var trades = []tradeDef{
	{key: "directing", label: "Directing", department: "Directing", jobs: []string{"Director", "Co-Director", "Series Director"}},
	{key: "acting", label: "Acting", department: "Acting"},
	{key: "writing", label: "Writing", department: "Writing"},
	{key: "music", label: "Music", department: "Sound", jobs: []string{"Original Music Composer", "Main Title Theme Composer", "Theme Song Performance",
		"Additional Music", "Music", "Music Director", "Music Arranger", "Music Producer", "Music Score Producer", "Songs", "Lyricist", "Conductor", "Orchestrator",
		"Musician", "Vocals", "Playback Singer", "Original Series Theme", "Opening/Ending Animation Music", "Compositor", "Composer"}},
	{key: "sound", label: "Sound", department: "Sound"},
	{key: "production", label: "Production", department: "Production"},
	{key: "camera", label: "Camera", department: "Camera"},
	{key: "editing", label: "Editing", department: "Editing"},
	{key: "art", label: "Art", department: "Art"},
	{key: "costume", label: "Costumes and make-up", department: "Costume & Make-Up"},
	{key: "effects", label: "Visual effects", department: "Visual Effects"},
	{key: "other", label: "Other jobs"},
}

// tradeOf is the trade of a job of a crew.
func tradeOf(department, job string) string {
	if job == "Creator" { // of a series, in a department of its own
		return "writing"
	}
	for _, t := range trades {
		if t.department == department && (t.jobs == nil || slices.Contains(t.jobs, job)) {
			return t.key
		}
	}
	return "other"
}

// TradeLabel is the name of a trade, in the language of the interface.
func TradeLabel(key string) string {
	for _, t := range trades {
		if t.key == key {
			return i18n.T(t.label)
		}
	}
	return ""
}

// DepartmentLabel names the main job of a person of a list, whose jobs are not
// known; "" when TMDB does not say it.
func DepartmentLabel(department string) string {
	switch department {
	case "":
		return ""
	case "Sound": // composers above all
		return i18n.T("Music and sound")
	case "Crew":
		return i18n.T("Crew")
	}
	for _, t := range trades {
		if t.department == department {
			return i18n.T(t.label)
		}
	}
	return ""
}

// jobLabels are the jobs that have a name in the interface. The others have that
// of their trade.
var jobLabels = map[string]string{
	"Director": "Director", "Co-Director": "Co-director", "Series Director": "Director", "Creator": "Creator",
	"Screenplay": "Screenplay", "Teleplay": "Teleplay", "Writer": "Writer", "Co-Writer": "Writer", "Story": "Story", "Original Story": "Story",
	"Novel": "Novel", "Book": "Novel", "Characters": "Characters", "Adaptation": "Adaptation", "Dialogue": "Dialogue", "Additional Dialogue": "Dialogue",
	"Original Music Composer": "Music", "Music": "Music", "Songs": "Songs", "Main Title Theme Composer": "Theme music", "Conductor": "Conductor",
	"Producer": "Producer", "Co-Producer": "Co-producer", "Executive Producer": "Executive producer", "Associate Producer": "Associate producer",
	"Director of Photography": "Cinematography", "Editor": "Editing", "Production Design": "Production design", "Costume Design": "Costume design",
	"Assistant Director": "Assistant director", "First Assistant Director": "Assistant director", "Second Assistant Director": "Assistant director",
	"Second Unit Director": "Second unit director", "Sound Designer": "Sound design", "Stunts": "Stunts",
}

// RoleLabel is what is shown under a title: the characters, or the jobs in the
// language of the interface.
func (w Work) RoleLabel(trade string) string {
	if len(w.Roles) == 0 || trade == "acting" {
		return cmp.Or(strings.Join(w.Roles, " / "), TradeLabel(trade))
	}
	var out []string
	for _, r := range w.Roles {
		label := TradeLabel(trade)
		if l := jobLabels[r]; l != "" {
			label = i18n.T(l)
		}
		if !slices.Contains(out, label) {
			out = append(out, label)
		}
	}
	return strings.Join(out, ", ")
}

// Wikidata returns the identifier of a person on Wikidata ("Q2263"), "" when TMDB
// has none.
func (c *Client) Wikidata(ctx context.Context, id int) (string, error) {
	var r struct {
		Wikidata string `json:"wikidata_id"`
	}
	err := c.get(ctx, "/person/"+strconv.Itoa(id)+"/external_ids", nil, &r)
	return r.Wikidata, err
}

// Person returns a person and their titles, by trade.
func (c *Client) Person(ctx context.Context, id int) (*Filmography, error) {
	return c.person(ctx, id, true)
}

func (c *Client) person(ctx context.Context, id int, keep bool) (*Filmography, error) {
	var p struct {
		personItem
		Credits struct {
			Cast []credit `json:"cast"`
			Crew []credit `json:"crew"`
		} `json:"combined_credits"`
	}
	if err := c.read(ctx, "/person/"+strconv.Itoa(id), url.Values{"append_to_response": {"combined_credits"}}, &p, keep); err != nil {
		return nil, err
	}
	if p.Adult && !c.adult {
		return nil, i18n.New("not found on TMDB")
	}
	works := map[string][]Work{}
	add := func(trade, role string, k credit) {
		k.unify()
		tv := k.Media == "tv"
		if k.ID <= 0 || k.Title == "" || !tv && k.Media != "movie" || !c.Shows(k.Summary) {
			return
		}
		list := works[trade]
		i := slices.IndexFunc(list, func(w Work) bool { return w.ID == k.ID && w.TV == tv })
		if i < 0 {
			i = len(list)
			list = append(list, Work{Summary: k.Summary, TV: tv})
			works[trade] = list
		}
		if role != "" && !slices.Contains(list[i].Roles, role) {
			list[i].Roles = append(list[i].Roles, role)
		}
	}
	for _, k := range p.Credits.Cast {
		if !k.guest() {
			add("acting", strings.TrimSpace(k.Character), k)
		}
	}
	for _, k := range p.Credits.Crew {
		if k.Job != "Thanks" && k.Job != "In Memory Of" {
			add(tradeOf(k.Department, k.Job), k.Job, k)
		}
	}
	f := &Filmography{ID: p.ID, Name: p.Name, ProfilePath: p.ProfilePath}
	for _, t := range trades {
		if list := works[t.key]; len(list) > 0 {
			slices.SortStableFunc(list, func(a, b Work) int {
				return cmp.Or(cmp.Compare(b.VoteCount, a.VoteCount), cmp.Compare(b.Popularity, a.Popularity))
			})
			f.Trades = append(f.Trades, Trade{t.key, list})
			delete(works, t.key)
		}
	}
	// what the person is known for first: music for a composer, else sound
	main := slices.IndexFunc(f.Trades, func(x Trade) bool {
		return slices.ContainsFunc(trades, func(t tradeDef) bool {
			return t.key == x.Key && t.department != "" && t.department == p.Department
		})
	})
	if main > 0 {
		first := f.Trades[main]
		f.Trades = slices.Insert(slices.Delete(f.Trades, main, main+1), 0, first)
	}
	return f, nil
}

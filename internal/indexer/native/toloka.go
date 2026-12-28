package native

// Toloka.to, a Ukrainian semi-private tracker: a free account.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/Toloka.cs) at
// commit 0317c7b22fd784744c7663fdbaaa629a0cd316d3. Only the categories of
// films and series are kept.

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/dom"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
)

func init() {
	cats := tolokaCategories()
	d := &Definition{
		ID: "toloka", Name: "Toloka.to", Description: "Toloka.to is a Semi-Private Ukrainian torrent site with a thriving file-sharing community",
		Language: "uk-UA", SemiPrivate: true, Links: []string{"https://toloka.to/"}, Upstream: "toloka",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
		required:  []string{"username", "password"},
		Settings: []cardigann.SettingsField{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "password", Type: "password", Label: "Password"},
			{Name: "freeleechOnly", Type: "checkbox", Label: "Freeleech only", Default: "false"},
			{Name: "stripCyrillicLetters", Type: "checkbox", Label: "Remove the Cyrillic letters from the titles", Default: "true"},
		},
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		_, body, err := ix.tolokaGet(ctx, tolokaLink(ix, cats, q))
		if err != nil {
			return nil, err
		}
		return tolokaParse(ix, string(body), cats), nil
	}
	d.download = func(ctx context.Context, ix *Indexer, link string) (*cardigann.DownloadResult, error) {
		resp, body, err := ix.tolokaGet(ctx, link)
		if err != nil {
			return nil, err
		}
		return ix.torrentFrom(resp, body)
	}
	register(d)
}

// tolokaAccount is the login of the site (Toloka.DoLogin and
// CheckIfLoginNeeded). It opens the session again by itself, giving new
// cookies with a page of results: the jar of the session keeps them.
var tolokaAccount = account{
	signedIn: tolokaSignedIn,
	login: func(ctx context.Context, ix *Indexer) error {
		link := ix.base() + "login.php"
		resp, body, err := ix.send(ctx, http.MethodPost, link,
			strings.NewReader(params{{"username", ix.setting("username")}, {"password", ix.Settings["password"]},
				{"autologin", "on"}, {"ssl", "on"}, {"redirect", ""}, {"login", "Вхід"}}.encode()),
			http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Referer": {link}})
		if err != nil {
			return err
		}
		if tolokaSignedIn(ix, resp, body) {
			return nil
		}
		message := ""
		if e, _ := dom.QuerySelector(dom.Parse(string(body)), "table.forumline table span.gen"); e != nil && len(e.Children) > 0 {
			message = e.Children[0].TextContent() // the links to try again come after it
		}
		return ix.loginRefused(resp, message)
	},
}

func tolokaSignedIn(_ *Indexer, _ *http.Response, body []byte) bool {
	return strings.Contains(string(body), "logout=true")
}

func (ix *Indexer) tolokaGet(ctx context.Context, link string) (*http.Response, []byte, error) {
	return ix.asMember(ctx, tolokaAccount, func(member *Indexer) (*http.Response, []byte, error) {
		return member.do(ctx, http.MethodGet, link, nil, http.Header{"Accept": {"text/html"}})
	})
}

// tolokaLink is the address of a search (TolokaRequestGenerator): the site
// has no search by episode.
func tolokaLink(ix *Indexer, cats catMap, q cardigann.Query) string {
	term := sanitize(q.Keywords)
	if q.TV && q.Season > 0 {
		term += " Сезон " + strconv.Itoa(q.Season)
	}
	if strings.TrimSpace(term) == "" {
		term = ""
	}
	p := params{{"o", "1"}, {"s", "2"}, {"nm", strings.ReplaceAll(term, "-", " ")}}
	if ix.flag("freeleechOnly") {
		p.add("sds", "1")
	}
	for _, c := range cats.trackers(q.Categories) {
		p.add("f[]", c)
	}
	return ix.base() + "tracker.php?" + p.encode()
}

// tolokaParse reads a page of results (TolokaParser.ParseResponse).
func tolokaParse(ix *Indexer, page string, cats catMap) []model.Release {
	rows, _ := dom.QuerySelectorAll(dom.Parse(page), "table.forumline > tbody > tr[class*=prow]")
	var out []model.Release
	for _, row := range rows {
		file, details := findAttr(row, "td:nth-child(6) > a", "href"), findAttr(row, "td:nth-child(3) > a", "href")
		if file == "" || details == "" { // the torrent waits for a moderator
			continue
		}
		r := model.Release{
			GUID: ix.base() + details, InfoURL: ix.base() + details, DownloadURL: ix.base() + file,
			Size: cardigann.GetBytes(find(row, "td:nth-child(7)")), Grabs: cardigann.CoerceInt(find(row, "td:nth-child(9)")),
			Seeders:              cardigann.CoerceInt(find(row, "td:nth-child(10) > b")),
			DownloadVolumeFactor: 1, UploadVolumeFactor: 1, MinimumRatio: 1,
		}
		if forum, err := url.Parse(findAttr(row, "td:nth-child(2) > a", "href")); err == nil {
			r.Categories = cats.newznab(forum.Query().Get("f"))
		}
		r.Title = tolokaTitle(find(row, "td:nth-child(3) > a"), r.Categories, ix.flag("stripCyrillicLetters"))
		r.Peers = r.Seeders + cardigann.CoerceInt(find(row, "td:nth-child(11) > b"))
		r.PublishDate, _ = time.Parse(time.DateOnly, find(row, "td:nth-child(13)"))
		for _, x := range []struct {
			image  string
			factor float64
		}{{"gold", 0}, {"authors", 0}, {"silver", 0.5}, {"bronze", 0.75}} {
			if e, _ := dom.QuerySelector(row, `img[src="images/`+x.image+`.gif"]`); e != nil {
				r.DownloadVolumeFactor = x.factor
				break
			}
		}
		out = append(out, r)
	}
	return out
}

// tolokaTVRules rewrite the seasons and the episodes of a series, in order
// (TolokaTitleParser).
var tolokaTVRules = []ruRule{
	{rx.MustCompile(`\s(\d+),(\d+)`, 0), " $1-$2"},
	{rx.MustCompile(`([\s-])Х+([\)\]])`, rx.IgnoreCase), "$1XX$2"},
	{rx.MustCompile(`(?:Сезон|Seasons?)\s*[:]*\s+(\d+-\d+)`, rx.IgnoreCase), "S$1"}, // several seasons
	{rx.MustCompile(`Сезон\s*[:]*\s+(\d+).+(?:Серії|Серія|Серій|Епізоди?)+\s*[:]*\s+(\d+(?:-\d+)?)\s*з\s*([\w?])`, rx.IgnoreCase), "S$1E$2 of $3"},
	{rx.MustCompile(`Сезон\s*[:]*\s+(\d+).+(?:Серії|Серія|Серій|Епізоди?)+\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "S$1E$2"},
	{rx.MustCompile(`Сезон\s*[:]*\s+(\d+)`, rx.IgnoreCase), "S$1"},
	{rx.MustCompile(`(?:Серії|Серія|Серій|Епізоди?)+\s*[:]*\s+(\d+(?:-\d+)?)\s*з\s*([\w?])`, rx.IgnoreCase), "E$1 of $2"},
	{rx.MustCompile(`(?:Серії|Серія|Серій|Епізоди?)+\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "E$1"},
	{rx.MustCompile(`Season\s*[:]*\s+(\d+).+(?:Episodes?)+\s*[:]*\s+(\d+(?:-\d+)?)\s*of\s*([\w?])`, rx.IgnoreCase), "S$1E$2 of $3"},
	{rx.MustCompile(`Season\s*[:]*\s+(\d+).+(?:Episodes?)+\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "S$1E$2"},
	{rx.MustCompile(`Season\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "S$1"},
	{rx.MustCompile(`(?:Episodes?)+\s*[:]*\s+(\d+(?:-\d+)?)\s*of\s*([\w?])`, rx.IgnoreCase), "E$1 of $2"},
	{rx.MustCompile(`(?:Episodes?)+\s*[:]+\s*[:]*\s+(\d+(?:-\d+)?)`, rx.IgnoreCase), "E$1"},
}

// tolokaRipRules and tolokaLastRules clean every name, before and after its
// first tags are moved.
var (
	tolokaRipRules = []ruRule{
		{rx.MustCompile(`\b-Rip\b`, rx.IgnoreCase), "Rip"},
		{rx.MustCompile(`\bHDTVRip\b`, rx.IgnoreCase), "HDTV"},
		{rx.MustCompile(`\bWEB-DLRip\b`, rx.IgnoreCase), "WEB-DL"},
		{rx.MustCompile(`\bWEBDLRip\b`, rx.IgnoreCase), "WEB-DL"},
		{rx.MustCompile(`\bWEBDL\b`, rx.IgnoreCase), "WEB-DL"},
	}
	tolokaLastRules = []ruRule{
		{rx.MustCompile(`\(\s*\/\s*`, 0), "("},
		{rx.MustCompile(`\s*\/\s*\)`, 0), ")"},
		{rx.MustCompile(`[\[\(]\s*[\)\]]`, 0), ""},
	}
)

const tolokaEdges = " &,.!?+-_|/\\:;ʼ`"

// tolokaTitle rewrites a name so that it is read like the others
// (TolokaTitleParser.Parse).
func tolokaTitle(title string, categories []int, stripCyrillic bool) string {
	apply := func(rules []ruRule) {
		for _, r := range rules {
			title = r.re.ReplaceAllString(title, r.repl)
		}
	}
	title = ruDashes.ReplaceAllString(title, "-")
	if slices.ContainsFunc(categories, func(c int) bool { return c/1000 == catTV/1000 }) {
		apply(tolokaTVRules)
	}
	if stripCyrillic {
		title = strings.Trim(ruStripCyrillic.ReplaceAllString(title, ""), " -")
	}
	apply(tolokaRipRules)
	title = ruMoveFirstTags(strings.Trim(title, tolokaEdges))
	apply(tolokaLastRules)
	title = strings.Trim(title, tolokaEdges)
	return strings.TrimSpace(ruSpaces.ReplaceAllString(title, " "))
}

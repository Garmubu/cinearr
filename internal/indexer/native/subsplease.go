package native

// SubsPlease, a public site of animes in Japanese with English subtitles.
//
// Ported from Prowlarr (src/NzbDrone.Core/Indexers/Definitions/SubsPlease.cs)
// at commit 3b8f0d5dffdf150ea70ae07db0c80c9fc3bce792.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/indexer/cardigann"
	"cinearr/internal/model"
	"cinearr/internal/rx"
	"cinearr/internal/torrent"
)

var (
	subspleaseName       = rx.MustCompile(`\[?SubsPlease\]?\s*`, rx.IgnoreCase)
	subspleaseResolution = rx.MustCompile(`\d{3,4}p`, rx.IgnoreCase)
	subspleaseSize       = rx.MustCompile(`\&xl=(?<size>\d+)`, rx.IgnoreCase)
)

func init() {
	d := &Definition{
		ID: "subsplease", Name: "SubsPlease", Description: "SubsPlease - A better HorribleSubs/Erai replacement", Language: "en-US",
		Links:     []string{"https://subsplease.org/", "https://subsplease.mrunblock.bond/", "https://subsplease.nocensor.click/"},
		Upstream:  "subsplease",
		Caps:      Caps{Movie: true, TV: true},
		RateLimit: 2 * time.Second, // the default of HttpIndexerBase
	}
	d.search = func(ctx context.Context, ix *Indexer, q cardigann.Query) ([]model.Release, error) {
		resp, body, err := ix.do(ctx, http.MethodGet, subspleaseURL(ix, q), nil, http.Header{"Accept": {"application/json"}})
		if err != nil {
			return nil, err
		}
		return subspleaseParse(ix, resp, body, q.TV)
	}
	register(d)
}

// subspleaseURL is the address of a search
// (SubsPleaseRequestGenerator.GetSearchRequests).
func subspleaseURL(ix *Indexer, q cardigann.Query) string {
	term := strings.TrimSpace(sanitize(q.Keywords))
	latest := term == ""
	if q.TV && !latest {
		// the season from the second one, as S2 rather than S02
		if q.Season > 1 {
			term += " S" + strconv.Itoa(q.Season)
		}
		if q.Episode > 0 {
			term += fmt.Sprintf(" %02d", q.Episode)
		}
	}
	p := params{{"tz", "UTC"}}
	if latest {
		p.add("f", "latest")
	} else {
		term = strings.TrimSpace(subspleaseName.ReplaceAllString(term, ""))
		if m := subspleaseResolution.FindStringMatch(term); m != nil {
			term = strings.TrimSpace(strings.ReplaceAll(term, m.String(), ""))
		}
		p.add("f", "search")
		p.add("s", term)
	}
	return strings.TrimRight(ix.base(), "/") + "/api/?" + p.encode()
}

// subspleaseRelease is an episode of the API (SubPleaseRelease).
type subspleaseRelease struct {
	ReleaseDate string     `json:"release_date"`
	Show        string     `json:"show"`
	Episode     flexString `json:"episode"`
	Downloads   []struct {
		Resolution flexString `json:"res"`
		Magnet     string     `json:"magnet"`
	} `json:"downloads"`
	Page string `json:"page"`
}

// subspleaseParse reads an answer of the API: a map of episodes, an empty
// list or nothing at all without a result (SubsPleaseParser.ParseResponse).
// The site gives neither the seeds nor, always, the size.
func subspleaseParse(ix *Indexer, resp *http.Response, body []byte, tv bool) ([]model.Release, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || string(body) == "[]" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
	}
	var out []model.Release
	for dec.More() { // in the order of the site
		var e subspleaseRelease
		if _, err := dec.Token(); err != nil || dec.Decode(&e) != nil {
			return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
		}
		categories := []int{catTVAnime}
		if strings.EqualFold(string(e.Episode), "movie") {
			categories = append(categories, catMoviesOther)
		} else if !tv { // Prowlarr keeps the categories searched
			continue
		}
		for _, d := range e.Downloads {
			if d.Magnet == "" {
				continue
			}
			r := model.Release{
				GUID: d.Magnet, MagnetURL: d.Magnet, InfoURL: ix.base() + "shows/" + e.Page + "/",
				// Ex: [SubsPlease] Shingeki no Kyojin (The Final Season) - 64 (1080p)
				Title:       fmt.Sprintf("[SubsPlease] %s - %s (%sp)", e.Show, e.Episode, d.Resolution),
				PublishDate: subspleaseDate(e.ReleaseDate), Size: subspleaseBytes(d.Magnet, string(d.Resolution)), Files: 1,
				Categories: categories, Seeders: 1, Peers: 2, MinimumRatio: 1, MinimumSeedTime: 172800, // 48 hours
				UploadVolumeFactor: 1,
			}
			if mg, err := torrent.ParseMagnet(d.Magnet); err == nil {
				r.InfoHash = mg.InfoHash
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// subspleaseBytes is the size the magnet link gives, else an estimate from
// the resolution (SubsPleaseParser.GetReleaseSize).
func subspleaseBytes(magnet, resolution string) int64 {
	if m := subspleaseSize.FindStringMatch(magnet); m != nil {
		if n, err := strconv.ParseInt(rx.Text(m, "size"), 10, 64); err == nil && n > 0 {
			return n
		}
	}
	switch resolution {
	case "1080":
		return 1395864371 // 1.3 GB
	case "720":
		return 700 << 20
	case "480":
		return 350 << 20
	}
	return 1 << 30
}

func subspleaseDate(s string) time.Time {
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC3339} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

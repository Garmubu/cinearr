// Package wikipedia finds the page of a person on Wikipedia, from the identifier
// that Wikidata gives to that person.
package wikipedia

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/proxy"
)

// API is the address of the API of Wikidata (a variable for the tests).
var API = "https://www.wikidata.org/w/api.php"

var item = regexp.MustCompile(`^Q[1-9][0-9]{0,11}$`)

// Page returns the address of the page of the Wikidata item id ("Q2263"), in the
// language lang of the interface, else in English; "" when there is neither.
// userAgent names the application, as Wikimedia asks.
func Page(ctx context.Context, id, lang, userAgent string) (string, error) {
	if !item.MatchString(id) {
		return "", nil
	}
	lang, _, _ = strings.Cut(lang, "-") // one Wikipedia for both Portuguese
	langs := slices.Compact([]string{lang, "en"})
	q := url.Values{"action": {"wbgetentities"}, "format": {"json"}, "ids": {id}, "props": {"sitelinks"}, "sitefilter": {strings.Join(langs, "wiki|") + "wiki"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, API+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := proxy.Client(proxy.Metadata, http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return "", diag.Quiet(i18n.T("Wikidata unreachable"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("answer of Wikidata: HTTP %d", resp.StatusCode)
	}
	var r struct {
		Entities map[string]struct {
			// an object, or an empty list when there is no page
			Links json.RawMessage `json:"sitelinks"`
		} `json:"entities"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return "", fmt.Errorf("answer of Wikidata: %w", err)
	}
	for _, e := range r.Entities { // one: its key is another id when the item was merged
		var links map[string]struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(e.Links, &links) != nil {
			continue
		}
		for _, l := range langs {
			if title := links[l+"wiki"].Title; title != "" {
				u := url.URL{Scheme: "https", Host: l + ".wikipedia.org", Path: "/wiki/" + strings.ReplaceAll(title, " ", "_")}
				return u.String(), nil
			}
		}
	}
	return "", nil
}

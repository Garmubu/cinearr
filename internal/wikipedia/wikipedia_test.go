package wikipedia

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPage(t *testing.T) {
	answers := map[string]string{
		"Q2263":  `{"entities":{"Q2263":{"id":"Q2263","sitelinks":{"frwiki":{"site":"frwiki","title":"Tom Hanks","badges":[]},"enwiki":{"site":"enwiki","title":"Tom Hanks","badges":[]}}}},"success":1}`,
		"Q8006":  `{"entities":{"Q8006":{"sitelinks":{"enwiki":{"site":"enwiki","title":"Someone? (actor, born 1950) & Söhne"}}}}}`,
		"Q100":   `{"entities":{"Q200":{"sitelinks":{"ptwiki":{"site":"ptwiki","title":"Alguém"}}}}}`, // merged into another item
		"Q4":     `{"entities":{"Q4":{"sitelinks":[]}}}`,
		"Q5":     `{"entities":{"Q5":{"id":"Q5","missing":""}},"success":1}`,
		"Q6":     `{"error":{"code":"no-such-entity","info":"Could not find an entity"}}`,
		"Q7":     `<html>`,
		"Q99999": "",
	}
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		q := r.URL.Query()
		if q.Get("action") != "wbgetentities" || q.Get("props") != "sitelinks" || q.Get("format") != "json" || r.UserAgent() != "Cinearr/test" {
			t.Errorf("asked %v by %s", q, r.UserAgent())
		}
		if q.Get("ids") == "Q99999" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if want := map[string]string{"Q2263": "frwiki|enwiki", "Q100": "ptwiki|enwiki", "Q4": "enwiki"}[q.Get("ids")]; want != "" && q.Get("sitefilter") != want {
			t.Errorf("%s: sites %q", q.Get("ids"), q.Get("sitefilter"))
		}
		_, _ = io.WriteString(w, answers[q.Get("ids")])
	}))
	old := API
	API = srv.URL
	t.Cleanup(func() { API = old; srv.Close() })
	for _, x := range []struct {
		id, lang, want string
		fails          bool
	}{
		{"Q2263", "fr", "https://fr.wikipedia.org/wiki/Tom_Hanks", false},
		{"Q8006", "de", "https://en.wikipedia.org/wiki/Someone%3F_%28actor,_born_1950%29_&_S%C3%B6hne", false},
		{"Q100", "pt-br", "https://pt.wikipedia.org/wiki/Algu%C3%A9m", false},
		{"Q4", "en", "", false},
		{"Q5", "fr", "", false},
		{"Q6", "fr", "", false},
		{"Q7", "fr", "", true},
		{"Q99999", "fr", "", true},
	} {
		if got, err := Page(context.Background(), x.id, x.lang, "Cinearr/test"); got != x.want || (err != nil) != x.fails {
			t.Errorf("%s in %s: %q, %v", x.id, x.lang, got, err)
		}
	}
	asked = 0
	for _, id := range []string{"", "Q", "Q0", "2263", "q2263", "Q22|Q23", "Q1&x=y", "Q1/../x"} {
		if got, err := Page(context.Background(), id, "fr", ""); got != "" || err != nil {
			t.Errorf("%q: %q, %v", id, got, err)
		}
	}
	if asked != 0 {
		t.Errorf("%d requests for something else than an item", asked)
	}
}

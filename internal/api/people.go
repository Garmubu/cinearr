package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"cinearr/internal/i18n"
	"cinearr/internal/tmdb"
	"cinearr/internal/wikipedia"
)

// peopleRoutes adds the routes of the People tab of Discover.
func (s *Server) peopleRoutes(h handle) {
	h("GET /api/people", s.people)
	h("GET /api/people/{id}", s.withID(s.person))
	h("GET /api/people/{id}/wikipedia", s.withID(s.wikipedia))
}

// personOut is a person of a list, with the main job in the language of the
// interface.
type personOut struct {
	tmdb.PersonSummary
	Job string `json:"job"`
}

func peopleOut(list []tmdb.PersonSummary) []personOut {
	out := make([]personOut, 0, len(list))
	for _, p := range list {
		out = append(out, personOut{p, tmdb.DepartmentLabel(p.Department)})
	}
	return out
}

// people searches for people by name.
func (s *Server) people(w http.ResponseWriter, r *http.Request) (any, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return map[string]any{"results": []personOut{}, "more": false}, nil
	}
	pageNum, _ := strconv.Atoi(r.URL.Query().Get("page"))
	list, hidden, more, err := s.App.TMDB().SearchPeople(r.Context(), q, pageNum)
	if err != nil {
		return nil, err
	}
	return map[string]any{"results": peopleOut(list), "hidden": hidden, "more": more}, nil
}

// wikipedia gives the address of the page of a person on Wikipedia, in the language
// of the interface or in English; "" when there is none.
func (s *Server) wikipedia(ctx context.Context, id int, _ *http.Request) (any, error) {
	item, err := s.App.TMDB().Wikidata(ctx, id)
	if err != nil {
		return nil, err
	}
	page, err := wikipedia.Page(ctx, item, i18n.Current(), "Cinearr/"+Version+" (https://github.com/Garmubu/cinearr)")
	return map[string]string{"url": page}, err
}

// person gives the titles of a person, by trade, marked like the lists of
// Discover, without waiting for their posters.
func (s *Server) person(ctx context.Context, id int, _ *http.Request) (any, error) {
	type workOut struct {
		summaryOut
		Role string `json:"role"`
	}
	type tradeOut struct {
		Key   string    `json:"key"`
		Title string    `json:"title"`
		Items []workOut `json:"items"`
	}
	c := s.App.TMDB()
	p, err := c.Person(ctx, id)
	if err != nil {
		return nil, err
	}
	groups := []tradeOut{}
	for _, t := range p.Trades {
		g := tradeOut{Key: t.Key, Title: tmdb.TradeLabel(t.Key), Items: make([]workOut, len(t.Works))}
		for _, tv := range []bool{false, true} {
			var list []tmdb.Summary
			var at []int
			for i, x := range t.Works {
				if x.TV == tv {
					list, at = append(list, x.Summary), append(at, i)
				}
			}
			for i, x := range s.markPosters(c, list, tv) {
				g.Items[at[i]] = workOut{x, t.Works[at[i]].RoleLabel(t.Key)}
			}
		}
		groups = append(groups, g)
	}
	out := map[string]any{"id": p.ID, "name": p.Name, "profile_path": p.ProfilePath, "groups": groups, "job": ""}
	if len(groups) > 0 {
		out["job"] = groups[0].Title
	}
	return out, nil
}

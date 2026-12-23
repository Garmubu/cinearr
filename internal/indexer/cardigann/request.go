package cardigann

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The requests of a search (Prowlarr's CardigannRequestGenerator).

type searchRequest struct {
	url    string
	method string
	form   url.Values
	vars   Vars
	path   SearchPathBlock
	header http.Header
}

func (ix *Indexer) queryVars(q Query) Vars {
	v := ix.baseVars()
	for _, k := range []string{"Type", "Q", "Limit", "Offset", "Extended", "APIKey", "Genre", "Movie", "Year", "IMDBID",
		"IMDBIDShort", "TMDBID", "Series", "Ep", "Season", "TVDBID", "TVRageID", "TVMazeID", "TraktID", "DoubanID",
		"Episode", "Album", "Artist", "Label", "Track", "Author", "Title", "Publisher"} {
		v[".Query."+k] = nil
	}
	v[".Query.Type"] = "movie"
	if q.TV {
		v[".Query.Type"] = "tvsearch"
		if q.Season > 0 {
			v[".Query.Season"] = strconv.Itoa(q.Season)
		}
		if q.Episode > 0 {
			v[".Query.Ep"] = strconv.Itoa(q.Episode)
		}
		if q.TvdbID > 0 {
			v[".Query.TVDBID"] = strconv.Itoa(q.TvdbID)
		}
		if es := q.EpisodeString(); es != "" {
			v[".Query.Episode"] = es
		}
	}
	if q.Keywords != "" {
		v[".Query.Q"] = q.Keywords
	}
	if q.Year > 0 && q.Keywords == "" {
		v[".Query.Year"] = strconv.Itoa(q.Year)
	}
	if q.ImdbID != "" {
		v[".Query.IMDBID"] = q.ImdbID
		v[".Query.IMDBIDShort"] = strings.TrimPrefix(q.ImdbID, "tt")
	}
	if q.TmdbID > 0 {
		v[".Query.TMDBID"] = strconv.Itoa(q.TmdbID)
	}
	return v
}

func (ix *Indexer) buildRequests(q Query) ([]searchRequest, error) {
	search := ix.Def.Search
	vars := ix.queryVars(q)
	mapped := ix.mapCategories(q.Categories)
	if len(mapped) == 0 {
		mapped = ix.defaultCats
	}
	var tokens []string
	for _, k := range []string{"Q", "Series", "Movie", "Year"} {
		if s, _ := vars[".Query."+k].(string); strings.TrimSpace(s) != "" {
			tokens = append(tokens, s)
		}
	}
	if s, _ := vars[".Query.Episode"].(string); s != "" {
		tokens = append(tokens, s)
	}
	vars[".Query.Keywords"] = strings.Join(tokens, " ")
	kw, err := ApplyFilters(vars.str(".Query.Keywords"), search.Keywordsfilters, vars)
	if err != nil {
		return nil, err
	}
	vars[".Keywords"] = kw

	var reqs []searchRequest
	seen := map[string]bool{}
	for _, sp := range search.Paths {
		pv := vars.clone()
		pv[".Categories"] = mapped
		if len(sp.Categories) > 0 && len(mapped) > 0 {
			negate := sp.Categories[0] == "!"
			var inter, except []string
			for _, c := range mapped {
				if containsStr(sp.Categories, c) {
					inter = append(inter, c)
				} else {
					except = append(except, c)
				}
			}
			has := len(inter) > 0
			if negate {
				has = !has
			}
			if !has {
				continue
			}
			if negate {
				pv[".Categories"] = except
			} else {
				pv[".Categories"] = inter
			}
		}
		p, err := ApplyTemplate(sp.Path, pv, url.QueryEscape)
		if err != nil {
			return nil, err
		}
		p = strings.ReplaceAll(p, "+", "%20")
		searchURL, err := ix.resolve(p, "")
		if err != nil {
			return nil, err
		}
		method := http.MethodGet
		if strings.EqualFold(sp.Method, "post") {
			method = http.MethodPost
		}
		var pairs [][2]string
		inputsList := []OrderedStrings{}
		if sp.Inheritinputs == nil || *sp.Inheritinputs {
			inputsList = append(inputsList, search.Inputs)
		}
		inputsList = append(inputsList, sp.Inputs)
		for _, inputs := range inputsList {
			for _, in := range inputs {
				if in.Key == "$raw" {
					raw, err := ApplyTemplate(in.Value, pv, url.QueryEscape)
					if err != nil {
						return nil, err
					}
					for _, part := range strings.Split(raw, "&") {
						kv := strings.SplitN(part, "=", 2)
						if kv[0] == "" {
							continue
						}
						val := ""
						if len(kv) == 2 {
							val = kv[1]
						}
						k, _ := url.QueryUnescape(kv[0])
						vv, _ := url.QueryUnescape(val)
						pairs = append(pairs, [2]string{k, vv})
					}
					continue
				}
				val, err := ApplyTemplate(in.Value, pv, nil)
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(val) != "" || search.AllowEmptyInputs {
					pairs = append(pairs, [2]string{in.Key, val})
				}
			}
		}
		var form url.Values
		if method == http.MethodGet && len(pairs) > 0 {
			sep := sp.Queryseparator
			if sep == "" {
				sep = "&"
			}
			var parts []string
			for _, kv := range pairs {
				parts = append(parts, encodeQueryComponent(kv[0], ix.Def.Encoding)+"="+encodeQueryComponent(kv[1], ix.Def.Encoding))
			}
			if strings.Contains(searchURL, "?") {
				searchURL += "&" + strings.Join(parts, sep)
			} else {
				searchURL += "?" + strings.Join(parts, sep)
			}
		} else if method == http.MethodPost {
			form = url.Values{}
			for _, kv := range pairs {
				form.Add(kv[0], kv[1])
			}
		}
		if method == http.MethodGet && seen[searchURL] {
			continue
		}
		seen[searchURL] = true
		hdr, err := ix.headers(search.Headers, pv)
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, searchRequest{url: searchURL, method: method, form: form, vars: pv, path: sp, header: hdr})
	}
	return reqs, nil
}

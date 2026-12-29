package cardigann

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/dom"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/torrent"
)

// The reading of the results of a search (Prowlarr's CardigannParser).

func (ix *Indexer) checkErrors(doc *dom.Node, blocks []ErrorBlock, vars Vars) error {
	for _, e := range blocks {
		if e.Selector == "" {
			continue
		}
		n, err := dom.QuerySelector(doc, e.Selector)
		if err != nil || n == nil {
			continue
		}
		msg := strings.TrimSpace(dom.Text(n))
		if e.Message != nil {
			if m, err := ix.handleSelector(*e.Message, doc, vars, false); err == nil && m != "" {
				msg = m
			}
		}
		return i18n.Errorf("error returned by %s: %s", ix.Name, msg)
	}
	return nil
}

func (ix *Indexer) parseResponse(resp *http.Response, body []byte, r searchRequest) ([]model.Release, error) {
	if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
		if strings.Contains(strings.ToLower(loc), "login") {
			return nil, i18n.Errorf("%s: redirected to the login page (session expired or invalid credentials)", ix.Name)
		}
		return nil, i18n.Errorf("%s: unexpected redirect to %s", ix.Name, loc)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	content := string(body)
	vars := r.vars
	search := ix.Def.Search
	var releases []model.Release

	if r.path.Response != nil && strings.EqualFold(r.path.Response.Type, "json") {
		if nr := r.path.Response.NoResultsMessage; nr != "" && strings.Contains(content, nr) {
			return nil, nil
		}
		var parsed any
		dec := json.NewDecoder(strings.NewReader(content))
		dec.UseNumber()
		if err := dec.Decode(&parsed); err != nil {
			return nil, i18n.Errorf("%s: invalid JSON answer", ix.Name)
		}
		if search.Rows.Count != nil {
			if cv, err := ix.handleJSONSelector(*search.Rows.Count, parsed, vars, true); err == nil {
				if n, err := strconv.Atoi(cv); err == nil && n < 1 {
					return nil, nil
				}
			}
		}
		rows, err := ix.jsonRows(parsed, search.Rows.Selector, vars)
		if err != nil {
			if search.Rows.MissingAttributeEqualsNoResults {
				return nil, nil
			}
			return nil, err
		}
		for _, row := range rows {
			selObj := row
			if search.Rows.Attribute != "" {
				v, ok := jsonSelect(row, search.Rows.Attribute)
				if !ok {
					if search.Rows.MissingAttributeEqualsNoResults {
						continue
					}
					continue
				}
				selObj = v
			}
			var mulRows []any
			if search.Rows.Multiple {
				switch x := selObj.(type) {
				case []any:
					mulRows = x
				case map[string]any:
					keys := make([]string, 0, len(x))
					for k := range x {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						mulRows = append(mulRows, x[k])
					}
				}
			} else {
				mulRows = []any{selObj}
			}
			for _, mr := range mulRows {
				rel, ok, err := ix.parseFields(vars, r.url, func(f SelectorBlock, required bool) (string, error) {
					parent := mr
					if strings.HasPrefix(f.Selector, "..") {
						parent = row
					}
					return ix.handleJSONSelector(f, parent, vars, required)
				})
				if err != nil {
					return nil, err
				}
				if ok {
					releases = append(releases, rel)
				}
			}
		}
		return ix.finish(releases), nil
	}

	if search.Preprocessingfilters != nil {
		c, err := ApplyFilters(content, search.Preprocessingfilters, vars)
		if err != nil {
			return nil, err
		}
		content = c
	}
	var doc *dom.Node
	if r.path.Response != nil && strings.EqualFold(r.path.Response.Type, "xml") {
		doc = dom.ParseXML(content)
	} else {
		doc = dom.Parse(content)
	}
	if err := ix.checkErrors(doc, search.Error, vars); err != nil {
		return nil, err
	}
	rowSel, err := ApplyTemplate(search.Rows.Selector, vars, nil)
	if err != nil {
		return nil, err
	}
	rows, err := dom.QuerySelectorAll(doc, rowSel)
	if err != nil {
		return nil, err
	}
	if after := search.Rows.After; after > 0 {
		var merged []*dom.Node
		for i := 0; i < len(rows); i++ {
			cur := rows[i]
			for j := 0; j < after && i+1+j < len(rows); j++ {
				next := rows[i+1+j]
				for c := next.FirstChild; c != nil; c = next.FirstChild {
					next.RemoveChild(c)
					cur.AppendChild(c)
				}
			}
			merged = append(merged, cur)
			i += after
		}
		rows = merged
	}
	skipped, firstSkip := 0, ""
	defer func() {
		if skipped > 0 {
			diag.Printf("[%s] %d result row(s) skipped out of %d: %s", ix.Name, skipped, len(rows), firstSkip)
		}
	}()
	for _, row := range rows {
		rel, ok, err := ix.parseFields(vars, r.url, func(f SelectorBlock, required bool) (string, error) {
			return ix.handleSelector(f, row, vars, required)
		})
		if err != nil {
			// Prowlarr logs and skips rows that fail to parse
			skipped++
			if firstSkip == "" {
				firstSkip = err.Error()
			}
			diag.Debugf("[%s] row skipped: %v", ix.Name, err)
			continue
		}
		if !ok {
			continue
		}
		if rel.PublishDate.IsZero() && search.Rows.Dateheaders != nil {
			// the element before, that before its parent when there is none
			before := func(n *dom.Node) *dom.Node {
				if prev := dom.Previous(n); prev != nil || dom.Parent(n) == nil {
					return prev
				}
				return dom.Previous(dom.Parent(n))
			}
			prev := before(row)
			for prev != nil {
				if v, err := ix.handleSelector(*search.Rows.Dateheaders, prev, vars, true); err == nil {
					if t, err := FromUnknown(v, ""); err == nil {
						rel.PublishDate = t
					}
					break
				}
				prev = before(prev)
			}
		}
		releases = append(releases, rel)
	}
	return ix.finish(releases), nil
}

func (ix *Indexer) finish(rels []model.Release) []model.Release {
	for i := range rels {
		r := &rels[i]
		if r.MagnetURL == "" && r.InfoHash != "" && ix.Def.Type != "private" {
			r.MagnetURL = torrent.BuildMagnet(r.InfoHash, r.Title)
		}
		if r.MagnetURL != "" && r.InfoHash == "" {
			if m, err := torrent.ParseMagnet(r.MagnetURL); err == nil {
				r.InfoHash = m.InfoHash
			}
		}
		if r.GUID == "" {
			r.GUID = firstNonEmpty(r.DownloadURL, r.MagnetURL, r.InfoURL, r.Title)
		}
	}
	return rels
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

var optionalFields = map[string]bool{"imdb": true, "imdbid": true, "tmdbid": true, "rageid": true, "tvdbid": true,
	"tvmazeid": true, "traktid": true, "doubanid": true, "poster": true, "banner": true, "description": true, "genre": true}

// parseFields ports the field loop of CardigannParser.
func (ix *Indexer) parseFields(vars Vars, searchURL string, get func(SelectorBlock, bool) (string, error)) (model.Release, bool, error) {
	var rel model.Release
	rel.DownloadVolumeFactor, rel.UploadVolumeFactor = 1, 1
	peersSet := false
	for _, field := range ix.Def.Search.Fields {
		parts := strings.Split(field.Key, "|")
		name := parts[0]
		mods := parts[1:]
		key := ".Result." + name
		optional := optionalFields[field.Key] || field.Block.Optional || containsStr(mods, "optional")
		value, err := get(field.Block, !optional)
		if err == nil && optional && strings.TrimSpace(value) == "" {
			def, derr := ApplyTemplate(field.Block.Default, vars, nil)
			if derr != nil || strings.TrimSpace(def) == "" {
				vars[key] = nil
				continue
			}
			value = def
		}
		if err != nil {
			if _, exists := vars[key]; !exists || optional {
				vars[key] = nil
			}
			if optional {
				continue
			}
			return rel, false, fmt.Errorf("field %s: %w", field.Key, err)
		}
		out, err := ix.applyField(&rel, name, value, mods, searchURL, &peersSet)
		if err != nil {
			if optional {
				vars[key] = nil
				continue
			}
			return rel, false, fmt.Errorf("field %s: %w", field.Key, err)
		}
		vars[key] = out
	}
	// row filters (andmatch...) are informational in Prowlarr
	if rel.Title == "" {
		return rel, false, nil
	}
	return rel, true, nil
}

func (ix *Indexer) applyField(r *model.Release, name, value string, mods []string, searchURL string, peersSet *bool) (string, error) {
	switch name {
	case "download":
		if value == "" {
			r.DownloadURL = ""
			return "", nil
		}
		if strings.HasPrefix(value, "magnet:") {
			r.MagnetURL = value
		} else {
			u, err := ix.resolve(value, searchURL)
			if err != nil {
				return "", err
			}
			r.DownloadURL = u
			value = u
		}
		r.GUID = value
	case "magnet":
		r.MagnetURL = value
	case "infohash":
		r.InfoHash = value
	case "details":
		u, err := ix.resolve(value, searchURL)
		if err != nil {
			return "", err
		}
		r.InfoURL = u
		value = u
	case "comments":
		if r.InfoURL == "" {
			if u, err := ix.resolve(value, searchURL); err == nil {
				r.InfoURL = u
			}
		}
	case "title":
		if containsStr(mods, "append") {
			r.Title += value
		} else {
			r.Title = value
		}
		value = r.Title
	case "category", "categorydesc":
		cats := ix.trackerCatToNewznab(value, name == "categorydesc")
		if len(cats) > 0 {
			if r.Categories == nil || containsStr(mods, "noappend") {
				r.Categories = cats
			} else {
				for _, c := range cats {
					if !containsInt(r.Categories, c) {
						r.Categories = append(r.Categories, c)
					}
				}
			}
		}
		parts := make([]string, len(r.Categories))
		for i, c := range r.Categories {
			parts[i] = strconv.Itoa(c)
		}
		value = strings.Join(parts, ",")
	case "size":
		r.Size = GetBytes(value)
		value = strconv.FormatInt(r.Size, 10)
	case "leechers":
		l := CoerceInt(value)
		if l >= 5000000 {
			l = 0
		}
		r.Peers += l
		*peersSet = true
		value = strconv.Itoa(l)
	case "seeders":
		s := CoerceInt(value)
		if s >= 5000000 {
			s = 0
		}
		r.Seeders = s
		r.Peers += s
		*peersSet = true
		value = strconv.Itoa(s)
	case "date":
		// an unreadable date must not drop the release (the date only
		// affects the displayed age)
		t, err := FromUnknown(value, "")
		if err != nil {
			diag.Debugf("[%s] unreadable date %q", ix.Name, value)
			return "", nil
		}
		r.PublishDate = t
		value = t.Format(time.RFC1123Z)
	case "files":
		r.Files = CoerceInt(value)
		value = strconv.Itoa(r.Files)
	case "grabs":
		r.Grabs = CoerceInt(value)
		value = strconv.Itoa(r.Grabs)
	case "downloadvolumefactor":
		r.DownloadVolumeFactor = CoerceDouble(value)
	case "uploadvolumefactor":
		r.UploadVolumeFactor = CoerceDouble(value)
	case "minimumratio":
		r.MinimumRatio = CoerceDouble(value)
	case "minimumseedtime":
		r.MinimumSeedTime = LongFromString(value)
	case "imdb", "imdbid":
		if n := LongFromString(value); n > 0 {
			r.ImdbID = fmt.Sprintf("tt%07d", n)
			value = strconv.FormatInt(n, 10)
		}
	case "tmdbid":
		r.TmdbID = int(LongFromString(value))
		value = strconv.Itoa(r.TmdbID)
	}
	return value, nil
}

// handleSelector ports CardigannBase.HandleSelector.
func (ix *Indexer) handleSelector(sel SelectorBlock, node *dom.Node, vars Vars, required bool) (string, error) {
	if sel.Text != nil {
		t, err := ApplyTemplate(*sel.Text, vars, nil)
		if err != nil {
			return "", err
		}
		return ApplyFilters(t, sel.Filters, vars)
	}
	selection := node
	if sel.Selector != "" {
		s, err := ApplyTemplate(sel.Selector, vars, nil)
		if err != nil {
			return "", err
		}
		root := node
		if strings.HasPrefix(s, ":root") {
			s = strings.TrimSpace(strings.TrimPrefix(s, ":root"))
			for root.Parent != nil {
				root = root.Parent
			}
		}
		compiled, err := dom.Compile(s)
		if err != nil {
			return "", err
		}
		if compiled.Match(node) && root == node {
			selection = node
		} else {
			selection = compiled.Query(root)
		}
		if selection == nil {
			if required {
				return "", fmt.Errorf("selector %q matches nothing", s)
			}
			return "", nil
		}
	}
	if sel.Remove != "" {
		if rm, err := dom.QuerySelectorAll(selection, sel.Remove); err == nil {
			for _, n := range rm {
				n.Parent.RemoveChild(n)
			}
		}
	}
	var value string
	switch {
	case len(sel.Case) > 0:
		found := false
		for _, c := range sel.Case {
			ok, err := dom.Matches(selection, c.Key)
			if err != nil {
				return "", err
			}
			if !ok {
				n, _ := dom.QuerySelector(selection, c.Key)
				ok = n != nil
			}
			if ok {
				v, err := ApplyTemplate(c.Value, vars, nil)
				if err != nil {
					return "", err
				}
				value = v
				found = true
				break
			}
		}
		if !found {
			if required {
				return "", errors.New("no case of the selector matches")
			}
			return "", nil
		}
	case sel.Attribute != "":
		v, ok := dom.Attr(selection, sel.Attribute)
		if !ok {
			if required {
				return "", fmt.Errorf("attribut %q absent", sel.Attribute)
			}
			return "", nil
		}
		value = v
	default:
		value = dom.Text(selection)
	}
	return ApplyFilters(strings.TrimSpace(value), sel.Filters, vars)
}

// handleJSONSelector ports CardigannBase.HandleJsonSelector.
func (ix *Indexer) handleJSONSelector(sel SelectorBlock, parent any, vars Vars, required bool) (string, error) {
	if sel.Text != nil {
		t, err := ApplyTemplate(*sel.Text, vars, nil)
		if err != nil {
			return "", err
		}
		return ApplyFilters(t, sel.Filters, vars)
	}
	var value string
	has := false
	if sel.Selector != "" {
		s, err := ApplyTemplate(strings.TrimLeft(sel.Selector, "."), vars, nil)
		if err != nil {
			return "", err
		}
		path, ok := jsonFieldSelector(parent, s)
		var tok any
		if ok {
			tok, ok = jsonSelect(parent, path)
		}
		if !ok {
			if required {
				return "", fmt.Errorf("JSON selector %q matches nothing", s)
			}
			return "", nil
		}
		value = jsonString(tok)
		has = true
	}
	if len(sel.Case) > 0 {
		found := false
		for _, c := range sel.Case {
			if (has && value == c.Key) || c.Key == "*" {
				v, err := ApplyTemplate(c.Value, vars, nil)
				if err != nil {
					return "", err
				}
				value, found = v, true
				break
			}
		}
		if !found {
			if required {
				return "", errors.New("no JSON case matches")
			}
			return "", nil
		}
	}
	return ApplyFilters(strings.TrimSpace(value), sel.Filters, vars)
}

// jsonRows ports JsonParseRowsSelector.
func (ix *Indexer) jsonRows(parsed any, rowSelector string, vars Vars) ([]any, error) {
	rs, err := ApplyTemplate(rowSelector, vars, nil)
	if err != nil {
		return nil, err
	}
	base := strings.SplitN(rs, ":", 2)[0]
	tok, ok := jsonSelect(parsed, base)
	if !ok {
		return nil, fmt.Errorf("JSON row selector %q not found", base)
	}
	arr, ok := tok.([]any)
	if !ok {
		if tok == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("JSON row selector %q: not an array", base)
	}
	filter := rs[len(base):]
	var out []any
	for _, row := range arr {
		if _, ok := jsonFieldSelector(row, filter); ok {
			out = append(out, row)
		}
	}
	return out, nil
}

// jsonFieldSelector ports JsonParseFieldSelector (":has(x)", ":not(x)",
// ":contains(x)" filters).
func jsonFieldSelector(obj any, sel string) (string, bool) {
	base := strings.SplitN(sel, ":", 2)[0]
	cur := obj
	if strings.TrimSpace(base) != "" {
		v, ok := jsonSelect(obj, base)
		if !ok {
			return "", false
		}
		cur = v
	}
	for _, f := range parseJSONFilters(sel[len(base):]) {
		switch f[0] {
		case "has":
			if _, ok := jsonFieldSelector(cur, f[1]); !ok {
				return "", false
			}
		case "not":
			if _, ok := jsonFieldSelector(cur, f[1]); ok {
				return "", false
			}
		case "contains":
			b, _ := json.Marshal(cur)
			if !strings.Contains(string(b), f[1]) && !strings.Contains(jsonString(cur), f[1]) {
				return "", false
			}
		}
	}
	return base, true
}

func parseJSONFilters(s string) [][2]string {
	var out [][2]string
	for len(s) > 0 && s[0] == ':' {
		open := strings.IndexByte(s, '(')
		if open < 0 {
			break
		}
		name := s[1:open]
		depth := 0
		end := -1
		for i := open; i < len(s); i++ {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
		}
		if end < 0 {
			break
		}
		out = append(out, [2]string{name, s[open+1 : end]})
		s = s[end+1:]
	}
	return out
}

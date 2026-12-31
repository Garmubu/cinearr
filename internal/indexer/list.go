package indexer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"cinearr/internal/i18n"
)

// The indexers go to another Cinearr, or to another application, in a file.
// docs/indexer-list.md describes it. It has its own fields, apart from those
// of the settings: these may change, the file must not.

const (
	listFormat  = "indexer-list"
	listVersion = 1

	// MaxList is the size of the largest file read. That of all the sites of
	// Prowlarr is smaller.
	MaxList = 1 << 20
)

// List is the content of the file.
type List struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	ExportedBy string      `json:"exportedBy"` // the application and its version
	ExportedAt string      `json:"exportedAt"`
	Indexers   []ListEntry `json:"indexers"`
}

// ListEntry is an indexer of the file.
type ListEntry struct {
	Kind         string            `json:"kind"`
	DefinitionID string            `json:"definitionId"`
	Name         string            `json:"name"`
	Enabled      bool              `json:"enabled"`
	Priority     int               `json:"priority"`
	BaseURL      string            `json:"baseUrl"` // "": the first address of its definition
	APIKey       string            `json:"apiKey"`
	Private      bool              `json:"private"`
	NoProxy      bool              `json:"noProxy"`
	Settings     map[string]string `json:"settings"`
}

// UnmarshalJSON reads an indexer that may lack some fields.
func (e *ListEntry) UnmarshalJSON(data []byte) error {
	type entry ListEntry
	x := entry{Enabled: true, Priority: defaultPriority}
	err := json.Unmarshal(data, &x)
	*e = ListEntry(x)
	return err
}

// Export returns the list of the indexers, those disabled included. by is the
// application that makes the file.
func (m *Manager) Export(ctx context.Context, cfgs []Config, by string, now time.Time) List {
	l := List{listFormat, listVersion, by, now.UTC().Format(time.RFC3339), make([]ListEntry, len(cfgs))}
	for i, c := range cfgs {
		if c.Settings == nil {
			c.Settings = map[string]string{}
		}
		l.Indexers[i] = ListEntry{Kind: cmp.Or(c.Kind, "cardigann"), DefinitionID: c.DefinitionID, Name: c.Name, Enabled: c.Enabled,
			Priority: c.Priority, BaseURL: c.BaseURL, APIKey: c.APIKey, Private: m.IsPrivate(ctx, c), NoProxy: c.NoProxy, Settings: c.Settings}
	}
	return l
}

// ReadList reads the content of a file. Its errors quote nothing of it: it
// holds passwords.
func ReadList(data []byte) (*List, error) {
	if len(data) > MaxList {
		return nil, i18n.New("this file is too large to be a list of indexers")
	}
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	damaged := i18n.New("this file is damaged: nothing was imported")
	var head struct{ Format, Version any }
	switch err := json.Unmarshal(data, &head); {
	case !json.Valid(data) && bytes.Contains(data, []byte(`"`+listFormat+`"`)):
		return nil, damaged
	case err != nil || head.Format != listFormat:
		return nil, i18n.New("this file is not a list of indexers")
	}
	if v, ok := head.Version.(float64); !ok || v < 1 {
		return nil, damaged
	} else if v > listVersion {
		return nil, i18n.Errorf("this file comes from a more recent application (version %v of the format): update Cinearr to import it", v)
	}
	var l List
	if json.Unmarshal(data, &l) != nil {
		return nil, damaged
	}
	if len(l.Indexers) == 0 {
		return nil, i18n.New("this list has no indexer")
	}
	return &l, nil
}

// States of an indexer of the file.
const (
	ListNew      = "new"      // it can be added
	ListPresent  = "present"  // it is configured already
	ListAdded    = "added"    // by MergeList
	ListReplaced = "replaced" // by MergeList
	ListIgnored  = "ignored"  // for a Reason
)

// ListItem is an indexer of the file being imported.
type ListItem struct {
	Name   string `json:"name"`
	Site   string `json:"site"` // its definition, or the server of a Torznab address
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`

	cfg Config
	at  int // place of the one configured already
}

func (it *ListItem) ignore(reason string) { it.State, it.Reason = ListIgnored, reason }

// config is the indexer that an entry describes.
func (e ListEntry) config() Config {
	c := Config{Kind: cmp.Or(e.Kind, "?"), DefinitionID: e.DefinitionID, Enabled: e.Enabled, Priority: min(max(e.Priority, 0), 50),
		BaseURL: strings.TrimSpace(e.BaseURL), Settings: e.Settings, NoProxy: e.NoProxy}
	if c.Kind == "torznab" {
		c.DefinitionID, c.APIKey, c.Private = "", e.APIKey, e.Private
	} else if c.BaseURL != "" {
		c.BaseURL = strings.TrimRight(c.BaseURL, "/") + "/"
	}
	c.Name = cmp.Or(strings.TrimSpace(e.Name), c.DefinitionID, "Torznab")
	return c
}

// CheckList reads the indexers of a file, and tells those that this version
// cannot use. It fails when the list of the sites is needed and cannot be
// read.
func (m *Manager) CheckList(ctx context.Context, l *List) ([]ListItem, error) {
	sites := map[string]bool{}
	var unread error
	if slices.ContainsFunc(l.Indexers, func(e ListEntry) bool { return e.Kind == "cardigann" }) {
		var defs []Meta
		defs, unread = m.Repo.List(ctx)
		for _, d := range defs {
			sites[d.ID] = sites[d.ID] || !d.Native
		}
	}
	items := make([]ListItem, len(l.Indexers))
	for i, e := range l.Indexers {
		c := e.config()
		reason := c.Check()
		address, err := url.Parse(c.BaseURL)
		if err != nil {
			address = &url.URL{} // refused below
		}
		web := (address.Scheme == "http" || address.Scheme == "https") && address.Host != ""
		it := &items[i]
		*it = ListItem{Name: c.Name, Site: cmp.Or(c.DefinitionID, address.Host), State: ListNew, cfg: c}
		switch {
		case reason != nil:
			it.ignore(reason.Error())
		case c.BaseURL != "" && !web:
			it.ignore(i18n.T("address not valid (http or https expected)"))
		case c.Kind == "cardigann" && !sites[c.DefinitionID]:
			if unread != nil {
				return nil, unread
			}
			it.ignore(i18n.T("unknown to this version of Cinearr"))
		}
	}
	return items, nil
}

// CompareList looks among the indexers there are for those of the file. A
// site may be configured twice, with two accounts: their names tell them
// apart, else their order.
func CompareList(items []ListItem, have []Config) {
	taken := make([]bool, len(have))
	for _, byName := range []bool{true, false} {
		for i := range items {
			it := &items[i]
			if it.State != ListNew {
				continue
			}
			for at, c := range have {
				if !taken[at] && sameSite(it.cfg, c) && (!byName || it.Name == c.Name) {
					it.State, it.at, taken[at] = ListPresent, at, true
					break
				}
			}
		}
	}
}

// sameSite reports whether two indexers are the same site: they have the same
// definition or, for Torznab, the same address.
func sameSite(a, b Config) bool {
	if a.Kind != cmp.Or(b.Kind, "cardigann") {
		return false
	}
	if a.Kind == "torznab" {
		return torznabFeed(a.BaseURL) == torznabFeed(b.BaseURL)
	}
	return a.DefinitionID == b.DefinitionID
}

// torznabFeed is a Torznab address without what may be written or left out.
func torznabFeed(address string) string {
	if u, err := url.Parse(strings.TrimSpace(address)); err == nil {
		u.Host = strings.ToLower(u.Host)
		address = u.String()
	}
	return strings.TrimSuffix(strings.TrimRight(address, "/"), "/api")
}

// MergeList returns the indexers there are, compared with those of the file
// just before (CompareList), and those of the file. The ones configured
// already are replaced, or stay as they are. One that is replaced keeps its
// id, by which the cross-seed knows it. None is removed.
func MergeList(items []ListItem, have []Config, replace bool) []Config {
	out := slices.Clone(have)
	for i := range items {
		it := &items[i]
		switch {
		case it.State == ListNew:
			it.cfg.ID = it.cfg.NewID(out)
			out = append(out, it.cfg)
			it.State = ListAdded
		case it.State == ListPresent && replace:
			it.cfg.ID = out[it.at].ID
			out[it.at] = it.cfg
			it.State = ListReplaced
		case it.State == ListPresent:
			it.ignore(i18n.T("already configured"))
		}
	}
	return out
}

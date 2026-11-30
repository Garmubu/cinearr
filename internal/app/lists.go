package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/lists"
	"cinearr/internal/model"
)

// Import lists (Radarr's and Sonarr's): each enabled list is read again
// every ListIntervalHours; its new titles are added to the library, and
// a title once handled is never added again, so a film deleted from the
// library stays deleted. A CSV file can also be imported once.

// listHistoryMax is the number of additions of one sync written one by one
// in the history; beyond it, one line counts the others (the history keeps
// 500 lines).
const listHistoryMax = 20

// maxNotFound is the number of titles TMDB does not know kept for display.
const maxNotFound = 30

// ListInfo is a list of the settings (or the last file imported, ID
// "file") with the result of its last sync.
type ListInfo struct {
	ID       string    `json:"id"`
	Name     string    `json:"name,omitempty"`
	Running  bool      `json:"running"`
	Progress string    `json:"progress,omitempty"`
	LastSync time.Time `json:"lastSync"`
	Error    string    `json:"error,omitempty"`
	Items    int       `json:"items"`
	Added    int       `json:"added"`
	NotFound []string  `json:"notFound,omitempty"`
}

// listRun is a sync or a file import in progress.
type listRun struct {
	progress string
}

// fileListID is the id of the last file imported.
const fileListID = "file"

// Lists returns the state of the import lists and of the last file import.
func (a *App) Lists() []ListInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []ListInfo
	for _, c := range a.Store.Settings().ImportLists {
		st := a.Store.ListState(c.ID)
		info := ListInfo{ID: c.ID, Name: listName(c), LastSync: st.LastSync, Error: st.Error, Items: st.Items, Added: st.Added, NotFound: st.NotFound}
		if r, ok := a.listRuns[c.ID]; ok {
			info.Running, info.Progress = true, r.progress
		}
		out = append(out, info)
	}
	if a.fileImport != nil {
		f := *a.fileImport
		if r, ok := a.listRuns[fileListID]; ok {
			f.Running, f.Progress = true, r.progress
		}
		out = append(out, f)
	}
	return out
}

func listName(c lists.Config) string {
	if n := strings.TrimSpace(c.Name); n != "" {
		return n
	}
	if info, ok := lists.Lookup(c.Kind); ok {
		return info.Name
	}
	return c.Kind
}

// claimList marks a list as being read; false when it already is.
func (a *App) claimList(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listRuns == nil {
		a.listRuns = map[string]*listRun{}
	}
	if _, ok := a.listRuns[id]; ok {
		return false
	}
	a.listRuns[id] = &listRun{}
	return true
}

func (a *App) releaseList(id string) {
	a.mu.Lock()
	delete(a.listRuns, id)
	a.mu.Unlock()
}

func (a *App) listProgress(id, msg string) {
	a.mu.Lock()
	if r, ok := a.listRuns[id]; ok {
		r.progress = msg
	}
	a.mu.Unlock()
}

// TestList reads the first page of a list, to check its settings.
func (a *App) TestList(ctx context.Context, cfg lists.Config) error {
	items, err := lists.Fetch(ctx, cfg, lists.Env{TMDB: a.TMDB(), Quick: true})
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return i18n.New("the list can be read but holds no title")
	}
	return nil
}

// SyncList starts reading a list of the settings in the background.
func (a *App) SyncList(id string) error {
	for _, c := range a.Store.Settings().ImportLists {
		if c.ID != id {
			continue
		}
		if !a.claimList(id) {
			return i18n.New("this list is already being read")
		}
		diag.Go("import list", func() {
			defer a.releaseList(id)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
			defer cancel()
			a.syncList(ctx, c)
		})
		return nil
	}
	return i18n.New("list not found")
}

// syncDueLists reads the enabled lists whose last sync is older than the
// interval of the settings, one after the other.
func (a *App) syncDueLists(ctx context.Context) {
	s := a.Store.Settings()
	ids := make([]string, 0, len(s.ImportLists))
	for _, c := range s.ImportLists {
		ids = append(ids, c.ID)
	}
	if err := a.Store.KeepListStates(ids); err != nil {
		diag.Printf("[lists] state not saved: %v", err)
	}
	every := time.Duration(max(s.ListIntervalHours, 1)) * time.Hour
	for _, c := range s.ImportLists {
		if !c.Enabled || time.Since(a.Store.ListState(c.ID).LastSync) < every || ctx.Err() != nil {
			continue
		}
		if !a.claimList(c.ID) {
			continue
		}
		func() {
			defer a.releaseList(c.ID)
			lctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
			defer cancel()
			a.syncList(lctx, c)
		}()
	}
}

// syncList reads a list and adds its new titles.
func (a *App) syncList(ctx context.Context, c lists.Config) {
	name := listName(c)
	st := a.Store.ListState(c.ID)
	if st.Memo == nil {
		st.Memo = map[string]string{}
	}
	a.listProgress(c.ID, i18n.T("Reading the list…"))
	items, err := lists.Fetch(ctx, c, lists.Env{TMDB: a.TMDB(), Memo: st.Memo})
	st.LastSync = time.Now()
	if err != nil {
		st.Error = err.Error()
		a.Log.Printf("[lists] %s: %s", name, diag.Detail(err))
		if err := a.Store.SetListState(c.ID, st); err != nil {
			a.Log.Printf("[lists] state not saved: %v", err)
		}
		return
	}
	seen := map[string]bool{}
	for _, k := range st.Seen {
		seen[k] = true
	}
	r := a.addItems(ctx, c.ID, items, seen, st.Memo, origin{list: name}, c.Search)
	st.Items, st.Added, st.NotFound, st.Error = len(items), r.added, r.notFound, ""
	if r.err != nil {
		st.Error = i18n.Tf("%d titles could not be added: %v", r.failed, r.err)
	}
	st.Seen = st.Seen[:0]
	for k := range seen {
		st.Seen = append(st.Seen, k)
	}
	slices.Sort(st.Seen)
	if err := a.Store.SetListState(c.ID, st); err != nil {
		a.Log.Printf("[lists] state not saved: %v", err)
	}
	a.searchAdded(ctx, c.ID, name, r.search)
}

// ImportListFile reads a CSV file and adds its titles in the background.
// The file is read at once, so a file that is not a table is refused
// right away.
func (a *App) ImportListFile(name string, data []byte, search bool) error {
	items, err := lists.ParseCSV(data)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return i18n.New("no title found in this file")
	}
	if len(items) > lists.MaxItems*5 {
		items = items[:lists.MaxItems*5]
	}
	if !a.claimList(fileListID) {
		return i18n.New("a file is already being imported")
	}
	a.mu.Lock()
	a.fileImport = &ListInfo{ID: fileListID, Name: name, LastSync: time.Now(), Items: len(items)}
	a.mu.Unlock()
	diag.Go("import file", func() {
		defer a.releaseList(fileListID)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		r := a.addItems(ctx, fileListID, items, nil, nil, origin{file: name}, search)
		a.mu.Lock()
		a.fileImport.Added, a.fileImport.NotFound, a.fileImport.LastSync = r.added, r.notFound, time.Now()
		if r.err != nil {
			a.fileImport.Error = i18n.Tf("%d titles could not be added: %v", r.failed, r.err)
		}
		a.mu.Unlock()
		a.searchAdded(ctx, fileListID, name, r.search)
	})
	return nil
}

// addResult is what an import added.
type addResult struct {
	added    int
	notFound []string
	failed   int
	err      error // the first failure other than a title unknown to TMDB
	search   []int // films to search
}

// addItems finds the titles on TMDB and adds those not seen yet. seen (nil
// for a file) receives the titles handled; a title whose addition failed is
// not in it, so the next sync tries it again.
func (a *App) addItems(ctx context.Context, id string, items []lists.Item, seen map[string]bool, memo map[string]string, o origin, search bool) addResult {
	var r addResult
	tm := a.TMDB()
	quiet := 0 // additions not written one by one in the history
	for i, it := range items {
		if ctx.Err() != nil {
			break
		}
		a.listProgress(id, i18n.Tf("Title %d of %d", i+1, len(items)))
		found, err := lists.Resolve(ctx, tm, it, memo)
		if errors.Is(err, lists.ErrNotFound) {
			if len(r.notFound) < maxNotFound {
				r.notFound = append(r.notFound, it.Label())
			}
			continue
		}
		if err != nil {
			r.failed++
			if r.err == nil {
				r.err = err
			}
			continue
		}
		key := found.Key()
		if seen != nil && seen[key] {
			continue
		}
		o2 := o
		if r.added >= listHistoryMax {
			o2 = origin{quiet: true}
		}
		var added bool
		if found.Media == lists.TV {
			_, added, err = a.addSeries(ctx, found.TmdbID, o2)
		} else {
			_, added, err = a.addMovie(ctx, found.TmdbID, o2)
			if added && search {
				r.search = append(r.search, found.TmdbID)
			}
		}
		if err != nil {
			r.failed++
			if r.err == nil {
				r.err = err
			}
			continue
		}
		if added {
			r.added++
			if o2.quiet {
				quiet++
			}
		}
		if seen != nil {
			seen[key] = true
		}
	}
	if quiet > 0 {
		from := o.list
		format := "%d other titles added to the library from the list %s"
		if from == "" {
			from, format = o.file, "%d other titles added to the library from the file %s"
		}
		a.record(model.HistoryEvent{Kind: "added"}, format, quiet, from)
	}
	return r
}

// searchAdded starts the automatic search of the films added by a list, one
// after the other so as not to flood the indexers.
func (a *App) searchAdded(ctx context.Context, id, name string, films []int) {
	if len(films) == 0 {
		return
	}
	if _, err := a.enabledIndexers(); err != nil {
		// one line for the whole list, not one per film
		a.record(model.HistoryEvent{Kind: "warning"}, "%s: %v", name, err)
		return
	}
	for i, f := range films {
		if ctx.Err() != nil {
			return
		}
		a.listProgress(id, i18n.Tf("Searching film %d of %d", i+1, len(films)))
		sctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		if err := a.AutoSearch(sctx, f); err != nil {
			if m, ok := a.Store.Movie(f); ok {
				a.history(f, "warning", "%s: %v", m.Title, err)
			}
		}
		cancel()
	}
}

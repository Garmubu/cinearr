package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cinearr/internal/app"
	"cinearr/internal/decision"
	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/lists"
	"cinearr/internal/player"
	"cinearr/internal/proxy"
	"cinearr/internal/quality"
	"cinearr/internal/store"
	"cinearr/internal/subtitles"
	"cinearr/internal/tmdb"
)

// settingsRoutes adds the routes of the settings, their tests, the players
// and the folder picker.
func (s *Server) settingsRoutes(h handle) {
	h("GET /api/settings", func(w http.ResponseWriter, r *http.Request) (any, error) { return s.App.Store.Settings(), nil })
	h("PUT /api/settings", s.saveSettings)
	h("POST /api/settings/test-client", s.testClient)
	h("GET /api/download-clients", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list := append([]dlclient.Info(nil), dlclient.Clients...)
		for i := range list {
			if list[i].Builtin {
				if home, err := os.UserHomeDir(); err == nil {
					list[i].DefaultPath = filepath.Join(home, "Downloads", "Cinearr")
				}
			}
		}
		return list, nil
	})
	h("POST /api/settings/test-tmdb", s.testTMDB)
	h("GET /api/subtitles/providers", s.subtitleCatalog)
	h("GET /api/i18n/{code}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return i18n.Catalog(r.PathValue("code")), nil
	})
	h("GET /api/defaults", func(w http.ResponseWriter, r *http.Request) (any, error) {
		// defaults that follow the language chosen at the first launch
		l := i18n.Lookup(r.URL.Query().Get("lang"))
		subs := []string{l.Code}
		if l.Code != "en" {
			subs = append(subs, "en")
		}
		return map[string]any{"language": l.TMDB, "profile": decision.ProfileForLanguage(l.Release),
			"subtitleLanguages": subs, "audioLang": l.Audio}, nil
	})
	h("POST /api/subtitles/test", s.testSubtitleProvider)
	h("GET /api/players", s.players)
	h("POST /api/players/{id}/install", s.installPlayer)
	h("GET /api/qualities", func(w http.ResponseWriter, r *http.Request) (any, error) { return quality.Definitions, nil })
	h("POST /api/fs/pick", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if s.ServerMode {
			return nil, errServerMode()
		}
		dir := r.URL.Query().Get("type") != "file"
		p, err := pickPath(dir, r.URL.Query().Get("title"))
		if err != nil {
			return nil, err
		}
		return map[string]string{"path": p}, nil
	})
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var v store.Settings
	if err := readJSON(r, &v); err != nil {
		return nil, err
	}
	cur := s.App.Store.Settings()
	v.UpdateChannel = cur.UpdateChannel // changed only by its own route (changeChannel)
	if v.Indexers == nil {
		v.Indexers = cur.Indexers // the settings page does not edit indexers
	}
	if v.OtherClients == nil {
		v.OtherClients = cur.OtherClients // sent by an older interface
	}
	if v.ImportLists == nil {
		v.ImportLists = cur.ImportLists
	}
	if v.ListIntervalHours == 0 {
		v.ListIntervalHours = cur.ListIntervalHours
	}
	if v.ListIntervalHours < 6 || v.ListIntervalHours > 168 {
		return nil, i18n.New("the list interval must be between 6 and 168 hours")
	}
	if err := checkLists(v.ImportLists); err != nil {
		return nil, err
	}
	// the path of "Other player" stays the user's own, even while another
	// player is selected; a player of the list is never kept there
	v.Player.Path = player.OwnPath(v.Player.Kind, strings.TrimSpace(v.Player.Path), s.App.Store.Dir())
	if v.Port == 0 {
		v.Port = cur.Port
	}
	if v.MinFreeSpaceMB < 0 {
		return nil, i18n.New("the free space to keep cannot be negative")
	}
	// the film pages follow the interface when they were in its language:
	// switching the interface from French to English shows English pages
	if v.UILanguage != cur.UILanguage && v.Language == cur.Language && cur.Language == i18n.Lookup(cur.UILanguage).TMDB {
		v.Language = i18n.Lookup(v.UILanguage).TMDB
	}
	px, err := proxy.Normalize(v.Proxy)
	if err != nil {
		return nil, err
	}
	v.Proxy = px
	if err := checkBuiltin(&v); err != nil {
		return nil, err
	}
	if v.RecycleDays < 0 || v.RecycleDays > 365 {
		return nil, i18n.New("the recycle bin duration must be between 0 and 365 days")
	}
	for i, l := range v.Subtitles.Languages {
		code, err := subtitles.NormalizeLanguage(l)
		if err != nil {
			return nil, err
		}
		v.Subtitles.Languages[i] = code
	}
	// a new language of the interface comes first in the subtitle languages
	// (the others are kept after it, in their order)
	if v.UILanguage != cur.UILanguage && v.UILanguage != "" {
		if code, err := subtitles.NormalizeLanguage(v.UILanguage); err == nil {
			v.Subtitles.Languages = subtitles.PreferLanguage(v.Subtitles.Languages, code)
		}
	}
	exts, err := quality.NormalizeExtensions(v.RejectedExtensions)
	if err != nil {
		return nil, err
	}
	v.RejectedExtensions = exts
	if v.LibraryPath != cur.LibraryPath || v.SeriesPath != cur.SeriesPath || v.Client.SavePath != cur.Client.SavePath ||
		fmt.Sprint(v.PathMappings) != fmt.Sprint(cur.PathMappings) {
		if err := app.CheckFolders(v, s.App.Store.Dir()); err != nil {
			return nil, err
		}
	}
	if v.LibraryPath != "" {
		if err := os.MkdirAll(v.LibraryPath, 0o755); err != nil {
			return nil, i18n.Errorf("library folder not accessible: %w", err)
		}
	}
	if v.SeriesPath != "" {
		if err := os.MkdirAll(v.SeriesPath, 0o755); err != nil {
			return nil, i18n.Errorf("series folder not accessible: %w", err)
		}
	}
	if err := s.App.Store.SaveSettings(v); err != nil {
		return nil, err
	}
	proxy.Set(v.Proxy)
	// a subtitle provider whose settings changed (a key of the user's own,
	// an account) is no longer paused for its past failures
	before := map[string]string{}
	for _, p := range cur.Subtitles.Providers {
		b, _ := json.Marshal(p)
		before[p.ID] = string(b)
	}
	for _, p := range v.Subtitles.Providers {
		if b, _ := json.Marshal(p); before[p.ID] != string(b) {
			subtitles.Pauses.OK(p.ID)
		}
	}
	if v.Language != cur.Language && v.SetupDone {
		// titles and summaries stored in the library are reloaded in the
		// new language, without restarting
		s.App.StartMetadataRefresh()
	}
	// a library folder changed: the stored paths follow it (the user moves
	// the files), then the folders are read again
	moved := false
	if v.LibraryPath != cur.LibraryPath {
		s.App.MoveLibrary(cur.LibraryPath, v.LibraryPath, false)
		moved = true
	}
	if v.SeriesPath != cur.SeriesPath {
		s.App.MoveLibrary(cur.SeriesPath, v.SeriesPath, true)
		moved = true
	}
	// the folders are read when they change, and when the setup wizard
	// ends (it saved them at an earlier step)
	if v.SetupDone && (moved || !cur.SetupDone) {
		s.App.StartScan()
	}
	if !v.Player.Cast {
		s.App.StopCast()
	}
	diag.SetDebug(v.Debug || s.ForceDebug)
	i18n.SetLanguage(v.UILanguage)
	return s.App.Store.Settings(), nil
}

// checkBuiltin checks the settings of the integrated client: a download
// folder of its own, a port, limits that make sense.
func checkBuiltin(v *store.Settings) error {
	c := &v.Client
	if c.Kind != dlclient.Builtin {
		return nil
	}
	c.SavePath = strings.TrimSpace(c.SavePath)
	if c.SavePath == "" || !filepath.IsAbs(c.SavePath) {
		return i18n.New("the integrated client needs a download folder (a full path)")
	}
	if c.Port == 0 {
		c.Port = dlclient.DefaultPort
	}
	if c.Port < 1024 || c.Port > 65535 {
		return i18n.New("the port of the integrated client must be between 1024 and 65535")
	}
	if c.DownLimit < 0 || c.UpLimit < 0 {
		return i18n.New("a speed limit cannot be negative")
	}
	return nil
}

func (s *Server) testClient(w http.ResponseWriter, r *http.Request) (any, error) {
	var v store.Settings
	if err := readJSON(r, &v); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	c, res, err := s.App.TestClient(ctx, v.Client)
	if err != nil {
		return nil, err
	}
	return map[string]string{"name": c.Name(), "version": res.Version, "warning": res.Warning}, nil
}

// players lists the players with their detection and installation state.
func (s *Server) players(w http.ResponseWriter, r *http.Request) (any, error) {
	dir := s.App.Store.Dir()
	st := s.App.Store.Settings().Player
	type entry struct {
		player.Info
		Path       string          `json:"path"`
		CanInstall bool            `json:"canInstall"`
		Hint       string          `json:"hint,omitempty"`
		Install    player.Progress `json:"install"`
	}
	var list []entry
	for _, p := range player.Players() {
		list = append(list, entry{Info: p, Path: player.Detect(p.ID, dir), CanInstall: player.CanInstall(p.ID),
			Hint: player.InstallHint(p.ID), Install: player.InstallStatus(p.ID)})
	}
	custom := r.URL.Query().Get("path")
	if custom == "" {
		custom = st.Path
	}
	kind, bundled := st.Kind, st.Bundled
	if q := r.URL.Query(); q.Has("kind") { // empty: the automatic choice
		kind, custom, bundled = q.Get("kind"), q.Get("path"), q.Get("bundled") == "1"
	}
	res := map[string]any{"players": list, "kind": st.Kind, "customPath": custom}
	if why, command := player.BundledProblem(); why != "" {
		res["bundledProblem"] = map[string]string{"why": why, "command": command}
	}
	if exe, err := player.Find(player.Automatic(kind, custom, bundled), custom, dir); err == nil {
		res["active"] = map[string]string{"path": exe, "family": player.Family(exe)}
	} else {
		res["error"] = err.Error()
	}
	if custom != "" {
		_, err := os.Stat(custom)
		res["customFound"] = err == nil
	}
	return res, nil
}

// installPlayer downloads a player in the background; the interface polls
// /api/players for the progress.
func (s *Server) installPlayer(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.ServerMode {
		return nil, errServerMode()
	}
	id := r.PathValue("id")
	if !player.CanInstall(id) {
		if h := player.InstallHint(id); h != "" {
			return nil, i18n.Errorf("automatic installation is not possible on this system: %s", h)
		}
		return nil, i18n.New("automatic installation is not possible on this system")
	}
	if player.InstallStatus(id).Running {
		return player.InstallStatus(id), nil
	}
	dir := s.App.Store.Dir()
	diag.Go("player installation", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		exe, err := player.Install(ctx, id, dir)
		if err != nil {
			diag.Printf("[player] installation of %s failed: %v", player.Name(id), err)
			return
		}
		diag.Printf("[player] %s installed: %s", player.Name(id), exe)
		// installing a player means choosing it
		st := s.App.Store.Settings()
		st.Player.Kind = id
		if err := s.App.Store.SaveSettings(st); err != nil {
			diag.Printf("[player] settings not saved: %v", err)
		}
	})
	return map[string]any{"running": true}, nil
}

// checkLists gives an id to the new import lists and refuses unknown
// kinds.
func checkLists(ls []lists.Config) error {
	ids := map[string]bool{}
	for i := range ls {
		c := &ls[i]
		if _, ok := lists.Lookup(c.Kind); !ok {
			return i18n.Errorf("unknown kind of list: %s", c.Kind)
		}
		if c.ID == "" || ids[c.ID] {
			b := make([]byte, 6)
			_, _ = rand.Read(b)
			c.ID = hex.EncodeToString(b)
		}
		ids[c.ID] = true
	}
	return nil
}

// subtitleCatalog lists the subtitle providers that can be added, with
// texts in the interface language.
func (s *Server) subtitleCatalog(w http.ResponseWriter, r *http.Request) (any, error) {
	list := subtitles.Catalog()
	for i := range list {
		p := &list[i]
		p.Name, p.Description = i18n.T(p.Name), i18n.T(p.Description)
		fields := make([]subtitles.Field, len(p.Fields))
		for j, f := range p.Fields {
			f.Label, f.Hint = i18n.T(f.Label), i18n.T(f.Hint)
			fields[j] = f
		}
		p.Fields = fields
	}
	return list, nil
}

// testSubtitleProvider checks the settings of one provider.
func (s *Server) testSubtitleProvider(w http.ResponseWriter, r *http.Request) (any, error) {
	var c subtitles.Config
	if err := readJSON(r, &c); err != nil {
		return nil, err
	}
	p, err := subtitles.BuildOne(c)
	if err != nil {
		return nil, err
	}
	t, ok := p.(subtitles.Tester)
	if !ok {
		return map[string]string{"message": i18n.T("no check available for this provider")}, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	msg, err := t.Test(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]string{"message": msg}, nil
}

func (s *Server) testTMDB(w http.ResponseWriter, r *http.Request) (any, error) {
	var v struct {
		Key      string `json:"key"`
		Language string `json:"language"`
	}
	if err := readJSON(r, &v); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	c := tmdb.New(v.Key, v.Language)
	if !c.Configured() {
		return nil, i18n.New("TMDB key missing: enter it in Settings")
	}
	res, err := c.Search(ctx, "Inception", 2010)
	if err != nil {
		return nil, err
	}
	return map[string]any{"results": len(res), "builtin": c.Builtin()}, nil
}

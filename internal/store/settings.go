package store

import (
	"fmt"

	"cinearr/internal/decision"
	"cinearr/internal/dlclient"
	"cinearr/internal/indexer"
	"cinearr/internal/lists"
	"cinearr/internal/proxy"
	"cinearr/internal/subtitles"
)

// The settings: their types, their default values and their migrations.

// SubtitleSettings configure automatic subtitles.
type SubtitleSettings struct {
	Auto            bool     `json:"auto"`
	Languages       []string `json:"languages"` // ISO 639-1, by preference
	HearingImpaired bool     `json:"hearingImpaired"`
	MinPercent      int      `json:"minPercent"`
	// Providers chosen by the user, with their settings (as in Bazarr).
	Providers []subtitles.Config `json:"providers"`

	// fields of versions before the choice of providers, migrated on load
	OpenSubtitlesKey  string `json:"openSubtitlesKey,omitempty"`
	OpenSubtitlesUser string `json:"openSubtitlesUser,omitempty"`
	OpenSubtitlesPass string `json:"openSubtitlesPass,omitempty"`
	SubDLKey          string `json:"subdlKey,omitempty"`
	IncludeAI         bool   `json:"includeAI,omitempty"`
}

// PlayerSettings configure the video player.
type PlayerSettings struct {
	// Kind is the chosen player (vlc, mpc-hc, mpv), "custom" for Path, or
	// "" to use the first one found.
	Kind string `json:"kind"`
	// Path is the executable the user chose for "custom" (used with an
	// empty Kind too). It is kept while another player is selected, so the
	// user can come back to it; it is never filled in by Cinearr (see
	// player.OwnPath).
	Path       string `json:"path"`
	Fullscreen bool   `json:"fullscreen"`
	AudioLang  string `json:"audioLang"` // e.g. "fre,fra,fr,eng,en"
	ExtraArgs  string `json:"extraArgs"`
	Resume     bool   `json:"resume"`
	// NoAutoWatched leaves out the marking of what was played in the
	// Cinearr player as watched (on by default).
	NoAutoWatched bool `json:"noAutoWatched,omitempty"`
	// Bundled lets the automatic choice take the Cinearr player on macOS
	// and Linux: new installations, or a choice of the user. The others
	// keep the player they had (player.Automatic).
	Bundled bool `json:"bundled,omitempty"`
	// Cast offers to play the films on a television of the network. Off, nothing
	// is sent there and no port is open.
	Cast bool `json:"cast,omitempty"`
}

// PathMapping translates a path reported by a torrent client running on
// another machine.
type PathMapping struct {
	Remote string `json:"remote"`
	Local  string `json:"local"`
}

// Settings is the whole configuration.
type Settings struct {
	SetupDone bool `json:"setupDone"`
	// UILanguage is the language of the interface (en, fr, es, it, de).
	UILanguage string `json:"uiLanguage"`
	// Language is the language of the film pages (TMDB, e.g. fr-FR).
	Language string `json:"language"`
	TMDBKey  string `json:"tmdbKey"`
	// IncludeAdult also shows the titles TMDB marks as adult in the search
	// and in Discover.
	IncludeAdult bool              `json:"includeAdult,omitempty"`
	Client       dlclient.Settings `json:"downloadClient"`
	// OtherClients keeps the settings of the torrent clients that are not
	// selected (by kind), so that choosing one again brings them back.
	OtherClients map[string]dlclient.Settings `json:"otherClients,omitempty"`
	// LegacyQBit is the qBittorrent block of versions before the choice of
	// client; it is migrated on load.
	LegacyQBit  *dlclient.Settings `json:"qbit,omitempty"`
	LibraryPath string             `json:"libraryPath"`
	// SeriesPath is the root folder of the series (Sonarr's root folder).
	SeriesPath        string `json:"seriesPath"`
	ImportMode        string `json:"importMode"` // hardlink (falls back to copy), copy, move
	RemoveAfterImport bool   `json:"removeAfterImport"`
	// MinFreeSpaceMB is the space left free when a file is copied into the
	// library (Radarr's and Sonarr's minimum free space, 100 MB).
	MinFreeSpaceMB int `json:"minFreeSpaceMB"`
	// RecycleDays keeps the files deleted from the library in a recycle bin
	// for this many days (0 = deleted at once).
	RecycleDays int `json:"recycleDays"`
	// RejectedExtensions are refused in the downloads of films and series,
	// in addition to the built-in dangerous and executable lists (Sonarr's
	// "Additional Rejected File Extensions").
	RejectedExtensions []string      `json:"rejectedExtensions"`
	PathMappings       []PathMapping `json:"pathMappings"`
	// SearchOnAdd searches and downloads as soon as a film is added (off by
	// default: the user starts the search from the film page).
	SearchOnAdd bool `json:"searchOnAdd"`
	// AutoGrab looks for another release when a download fails.
	AutoGrab  bool             `json:"autoGrab"`
	Profile   decision.Profile `json:"profile"`
	Indexers  []indexer.Config `json:"indexers"`
	Subtitles SubtitleSettings `json:"subtitles"`
	Player    PlayerSettings   `json:"player"`
	// ImportLists fill the library (Radarr's and Sonarr's import lists);
	// they are read again every ListIntervalHours.
	ImportLists       []lists.Config `json:"importLists"`
	ListIntervalHours int            `json:"listIntervalHours"`
	// Proxy sends the indexer requests (and optionally TMDB and the
	// subtitles) through an HTTP or SOCKS5 proxy, for instance a VPN's.
	Proxy proxy.Settings `json:"proxy"`
	Port  int            `json:"port"`
	Debug bool           `json:"debug"` // verbose log
	// UpdateNotice offers, in a small window at the start of the
	// interface, a newer version published on GitHub.
	UpdateNotice bool `json:"updateNotice"`
	// UpdateChannel is "stable" or "beta"; empty: the channel of the
	// running version (update.Channel). Optional, ignored by older
	// versions.
	UpdateChannel string `json:"updateChannel,omitempty"`
	// CrossSeed shares the downloads already imported on other trackers
	// (off by default). Absent from the file until the user turns it on;
	// ignored by older versions.
	CrossSeed *CrossSeedSettings `json:"crossSeed,omitempty"`
}

// CrossSeedSettings are the settings of the cross-seed.
type CrossSeedSettings struct {
	Enabled  bool     `json:"enabled"`
	Indexers []string `json:"indexers,omitempty"` // ids of the indexers searched; none by default
	Backfill bool     `json:"backfill,omitempty"` // also the downloads imported before
}

// CrossSeedOn returns the settings of the cross-seed when it is turned on.
func (st Settings) CrossSeedOn() (CrossSeedSettings, bool) {
	if st.CrossSeed == nil || !st.CrossSeed.Enabled {
		return CrossSeedSettings{}, false
	}
	return *st.CrossSeed, true
}

// Defaults returns a first-run configuration.
func Defaults() Settings {
	return Settings{
		Language:           "en-US",
		Client:             dlclient.Settings{Kind: dlclient.QBittorrent, URL: "http://127.0.0.1:8080", Category: "cinearr", RatioLimit: -2, SeedingTimeLimit: -2},
		ImportMode:         "hardlink",
		MinFreeSpaceMB:     100,
		RecycleDays:        7,
		RejectedExtensions: []string{},
		AutoGrab:           true,
		Profile:            decision.ProfileForLanguage("English"),
		Subtitles:          SubtitleSettings{Auto: true, Languages: []string{"en"}, MinPercent: 50, Providers: []subtitles.Config{}},
		Player:             PlayerSettings{Fullscreen: false, AudioLang: "eng,en", Resume: true},
		ImportLists:        []lists.Config{},
		ListIntervalHours:  24,
		Port:               7979,
		Proxy:              proxy.Defaults(),
		UpdateNotice:       true,
	}
}

// FirstRun returns the settings of a new installation or of a reset: the
// defaults, plus OpenSubtitles.com enabled with the key provided with
// Cinearr when this build has one (the user can edit or remove it). It is
// never applied to existing settings, so a provider the user removed does
// not come back.
func FirstRun() Settings {
	s := Defaults()
	s.Player.Bundled = true
	if subtitles.BuiltinOpenSubtitlesKey != "" {
		s.Subtitles.Providers = []subtitles.Config{{ID: "opensubtitles", Enabled: true}}
	}
	return s
}

// migrate converts settings written by older versions.
func (st *Settings) migrate() {
	if st.LegacyQBit != nil {
		// files written before the client choice only had "qbit"
		if st.Client.URL == "" || st.Client == Defaults().Client {
			st.Client = *st.LegacyQBit
			st.Client.Kind = dlclient.QBittorrent
		}
		st.LegacyQBit = nil
	}
	if st.Client.Kind == "" {
		st.Client.Kind = dlclient.QBittorrent
	}
	// the selected client is in Client, never in OtherClients; unknown
	// kinds are dropped
	for kind := range st.OtherClients {
		if kind == st.Client.Kind || !knownClient(kind) {
			delete(st.OtherClients, kind)
		}
	}
	// versions before the choice of language were in French only
	if st.SetupDone && st.UILanguage == "" {
		st.UILanguage = "fr"
	}
	sub := &st.Subtitles
	if sub.OpenSubtitlesKey != "" || sub.OpenSubtitlesUser != "" {
		sub.Providers = append(sub.Providers, subtitles.Config{ID: "opensubtitles", Enabled: true, Settings: map[string]string{
			"apiKey": sub.OpenSubtitlesKey, "username": sub.OpenSubtitlesUser, "password": sub.OpenSubtitlesPass,
			"includeAI": fmt.Sprint(sub.IncludeAI)}})
	}
	if sub.SubDLKey != "" {
		sub.Providers = append(sub.Providers, subtitles.Config{ID: "subdl", Enabled: true, Settings: map[string]string{"apiKey": sub.SubDLKey}})
	}
	sub.OpenSubtitlesKey, sub.OpenSubtitlesUser, sub.OpenSubtitlesPass, sub.SubDLKey, sub.IncludeAI = "", "", "", "", false
	if sub.Providers == nil {
		sub.Providers = []subtitles.Config{}
	}
	// the HDR term of the default profile did not see HDR alone; one of the user stays
	for i, x := range st.Profile.Preferred {
		if x.Term == decision.OldHDRTerm {
			st.Profile.Preferred[i].Term = decision.HDRTerm
		}
	}
	// the cross-seed stays out of the file while it was never used
	if c := st.CrossSeed; c != nil && !c.Enabled && len(c.Indexers) == 0 && !c.Backfill {
		st.CrossSeed = nil
	}
	// versions before the import lists
	if st.ImportLists == nil {
		st.ImportLists = []lists.Config{}
	}
	if st.ListIntervalHours == 0 {
		st.ListIntervalHours = 24
	}
}

func knownClient(kind string) bool {
	for _, c := range dlclient.Clients {
		if c.ID == kind {
			return true
		}
	}
	return false
}

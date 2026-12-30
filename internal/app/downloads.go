package app

import (
	"context"
	"strings"
	"time"

	"cinearr/internal/bt"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
	"cinearr/internal/parser"
)

// The Downloads page: one row per torrent, whatever the client. The
// downloads of the films and series followed by Cinearr come from the
// library, as the last poll of the client left them; those of the
// integrated client, and its other torrents (the finished ones it seeds),
// come from the client itself. The cross-seeds are left out: they are
// shown on the page of their film or series.

// TorrentRow is a torrent of the Downloads page. The values that the
// client does not tell are absent.
type TorrentRow struct {
	Hash string `json:"hash"`
	Name string `json:"name"` // of the torrent, or of the release
	// The film or the series it belongs to, when there is one.
	Title  string `json:"title,omitempty"` // "Inception (2010)", "Twin Peaks · S02E01"
	Poster string `json:"poster,omitempty"`
	Movie  int    `json:"movie,omitempty"`
	Series int    `json:"series,omitempty"`

	State      string   `json:"state"` // those of bt, importing and extracting
	Queue      int      `json:"queue,omitempty"`
	Size       int64    `json:"size"`
	Progress   float64  `json:"progress"`
	Seeds      *int     `json:"seeds,omitempty"`
	SwarmSeeds *int     `json:"swarmSeeds,omitempty"`
	Peers      *int     `json:"peers,omitempty"` // connected, without the seeds
	SwarmPeers *int     `json:"swarmPeers,omitempty"`
	DownRate   int64    `json:"downRate"`
	UpRate     *int64   `json:"upRate,omitempty"`
	ETA        int64    `json:"eta"` // seconds, < 0 unknown
	Uploaded   *int64   `json:"uploaded,omitempty"`
	Ratio      *float64 `json:"ratio,omitempty"`

	Error        string    `json:"error,omitempty"`
	TrackerError string    `json:"trackerError,omitempty"`
	Added        time.Time `json:"added,omitzero"`
	Completed    time.Time `json:"completed,omitzero"`
	Indexer      string    `json:"indexer,omitempty"`
	Quality      string    `json:"quality,omitempty"`
	HDR          []string  `json:"hdr,omitempty"`
	// Followed: a download of the library in progress, that can be cancelled.
	Followed bool `json:"followed,omitempty"`
	Checked  bool `json:"checked,omitempty"` // Followed: file list verified

	// Integrated client only.
	Integrated  bool   `json:"integrated,omitempty"`
	Done        bool   `json:"done,omitempty"`
	Paused      bool   `json:"paused,omitempty"`
	Private     bool   `json:"private,omitempty"`
	ContentPath string `json:"contentPath,omitempty"`
	Downloaded  int64  `json:"downloaded,omitempty"`
	// Share is what deleting its files would do, once it is imported.
	Share *Share `json:"share,omitempty"`
}

// DownloadsView is the content of the Downloads page.
type DownloadsView struct {
	Torrents []TorrentRow `json:"torrents"`
	// Integrated: the integrated client is the one of the settings, or
	// still has torrents.
	Integrated bool `json:"integrated"`
	Proxy      bool `json:"proxy"` // its transfers go through the proxy
	Port       int  `json:"port"`
	// OpenPort is the port the router opened, 0 when it did not.
	OpenPort int   `json:"openPort,omitempty"`
	Freeable int64 `json:"freeable"`
	// DHT is the state of the DHT of the integrated client (bt.DHTOn…).
	DHT      string `json:"dht,omitempty"`
	DHTNodes int    `json:"dhtNodes,omitempty"`
}

// owner is the film or the series a torrent belongs to.
type owner struct {
	ref           Ref
	title, poster string
}

func movieOwner(m model.Movie) owner {
	return owner{ref: MovieRef(m.TmdbID), title: movieLabel(m), poster: m.PosterPath}
}

func seriesOwner(s model.Series, label string) owner {
	return owner{ref: SeriesRef(s.TmdbID), title: s.Title + " · " + label, poster: s.PosterPath}
}

func (o owner) fill(r *TorrentRow) {
	r.Title, r.Poster, r.Movie, r.Series = o.title, o.poster, o.ref.Movie, o.ref.Series
}

// Downloads returns the rows of the Downloads page.
func (a *App) Downloads() DownloadsView {
	st := a.Store.Settings()
	out := DownloadsView{Torrents: []TorrentRow{}, Integrated: st.Client.Kind == dlclient.Builtin,
		Proxy: st.Proxy.Torrents && st.Proxy.URL() != nil}
	at := map[string]int{} // hash → row
	follow := func(o owner, d model.Download, importing bool) {
		r := TorrentRow{Hash: strings.ToUpper(d.Hash), Name: d.ReleaseTitle, State: d.State, Size: d.Size, Progress: d.Progress,
			Seeds: &d.Seeds, SwarmSeeds: d.SwarmSeeds, Peers: d.Peers, SwarmPeers: d.SwarmPeers, DownRate: d.DlSpeed, UpRate: d.UpSpeed,
			ETA: d.ETA, Uploaded: d.Uploaded, Ratio: d.Ratio, Added: d.Added, Indexer: d.Indexer, Quality: d.QualityName, HDR: parser.ParseHDR(d.ReleaseTitle), Followed: true, Checked: d.Checked}
		o.fill(&r)
		if importing {
			r.State = "importing"
		}
		if importing && d.Extracting {
			r.State = "extracting"
		}
		at[r.Hash] = len(out.Torrents)
		out.Torrents = append(out.Torrents, r)
	}
	imported := map[string]owner{} // torrents of the files of the library
	for _, m := range a.Store.Movies() {
		if m.Download != nil {
			follow(movieOwner(m), *m.Download, m.Status == model.StatusImporting)
		}
		if m.File != nil && m.File.TorrentHash != "" {
			imported[strings.ToUpper(m.File.TorrentHash)] = movieOwner(m)
		}
	}
	for _, s := range a.Store.AllSeries() {
		for _, d := range s.Downloads {
			follow(seriesOwner(s, d.Label), d.Download, d.Importing)
		}
		for _, j := range seasonTorrents(s, 0) {
			imported[j.hash] = seriesOwner(s, episodeLabel(j.keys))
		}
	}
	e := a.Engine()
	if e == nil || !e.Started() {
		return out
	}
	out.Port, out.OpenPort = e.Port(), e.OpenPort()
	out.DHT, out.DHTNodes = e.DHT()
	shares := a.Shares()
	for _, t := range e.List() {
		if t.SeedOnly {
			continue
		}
		out.Integrated = true
		i, ok := at[t.Hash]
		if !ok {
			i = len(out.Torrents)
			out.Torrents = append(out.Torrents, TorrentRow{Hash: t.Hash, Name: t.Name})
			if o, ok := imported[t.Hash]; ok {
				o.fill(&out.Torrents[i])
			}
		}
		out.Torrents[i].integrated(t)
		if sh, ok := shares[t.Hash]; ok && t.Done {
			out.Torrents[i].Share = &sh
			out.Freeable += sh.Freeable
		}
	}
	return out
}

// integrated fills a row with what the integrated client knows.
func (r *TorrentRow) integrated(t bt.Status) {
	if r.State != "importing" && r.State != "extracting" {
		r.State = t.State
	}
	peers := t.Peers - t.Seeds
	r.Integrated, r.Queue, r.Size, r.Progress = true, t.Queue, t.Size, t.Progress
	r.Seeds, r.SwarmSeeds, r.Peers, r.SwarmPeers = &t.Seeds, &t.SwarmSeeds, &peers, &t.SwarmPeers
	r.DownRate, r.UpRate, r.ETA, r.Ratio = t.DownRate, &t.UpRate, t.ETA, &t.Ratio
	r.Error, r.TrackerError, r.Completed = t.Error, t.TrackerError, t.Completed
	r.Done, r.Paused, r.Private, r.ContentPath = t.Done, t.Paused, t.Private, t.ContentPath
	r.Downloaded, r.Uploaded = t.Downloaded, &t.Uploaded
	if r.Added.IsZero() {
		r.Added = t.Added
	}
	if r.Indexer == "" && len(t.Labels) > 0 { // "indexer:Site" (indexerTag)
		_, r.Indexer, _ = strings.Cut(t.Labels[0], ":")
	}
}

// TorrentFile is a file of a torrent of the Downloads page.
type TorrentFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// TorrentTracker is a tracker of a torrent of the Downloads page: its site,
// never its address, which holds the passkey.
type TorrentTracker struct {
	Site    string `json:"site"`
	Status  string `json:"status,omitempty"` // dlclient.TrackerWorking…
	Seeds   *int   `json:"seeds,omitempty"`
	Peers   *int   `json:"peers,omitempty"`
	Message string `json:"message,omitempty"`
}

// clientOf returns the client that has a torrent of the Downloads page: the
// integrated one keeps its torrents when another client is chosen.
func (a *App) clientOf(hash string) (dlclient.Client, error) {
	if e := a.Engine(); e != nil && e.Started() {
		if t, ok := e.Get(hash); ok && !t.SeedOnly {
			return dlclient.NewBuiltin(e, a.Store.Settings().Client, a.keepFile), nil
		}
	}
	for _, r := range a.Downloads().Torrents {
		if strings.EqualFold(r.Hash, hash) {
			return a.Downloader(), nil
		}
	}
	return nil, i18n.New("this torrent is no longer in the list")
}

// TorrentFiles lists the files of a torrent of the Downloads page.
func (a *App) TorrentFiles(ctx context.Context, hash string) ([]TorrentFile, error) {
	dc, err := a.clientOf(hash)
	if err != nil {
		return nil, err
	}
	list, err := dc.Files(ctx, hash)
	if err != nil {
		return nil, err
	}
	out := []TorrentFile{}
	for _, f := range list {
		out = append(out, TorrentFile{Path: f.Path, Size: f.Size})
	}
	return out, nil
}

// TorrentTrackers lists the trackers of a torrent of the Downloads page.
func (a *App) TorrentTrackers(ctx context.Context, hash string) ([]TorrentTracker, error) {
	dc, err := a.clientOf(hash)
	if err != nil {
		return nil, err
	}
	list, err := dc.Trackers(ctx, hash)
	if err != nil {
		return nil, err
	}
	out := []TorrentTracker{}
	for _, t := range list {
		out = append(out, TorrentTracker{Site: t.Site, Status: t.Status, Seeds: told(t.Seeds), Peers: told(t.Peers), Message: t.Message})
	}
	return out, nil
}

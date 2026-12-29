package dlclient

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"cinearr/internal/bt"
	"cinearr/internal/i18n"
)

// builtin is the integrated client (internal/bt), run by Cinearr itself.
type builtin struct {
	e    *bt.Session
	s    Settings
	keep func(path, dir string) bool
}

// NewBuiltin drives the integrated client e (the app's) with the settings
// s; keep protects files from the deletion of the files of a torrent (the
// files of the library).
func NewBuiltin(e *bt.Session, s Settings, keep func(path, dir string) bool) Client {
	return &builtin{e: e, s: s, keep: keep}
}

// DefaultPort is the listening port proposed for the integrated client.
const DefaultPort = 51420

var errNotStarted = errors.New("the integrated client is not started")

func (c *builtin) Name() string { return Name(Builtin) }

// Test checks the download folder and the port.
func (c *builtin) Test(ctx context.Context) (TestResult, error) {
	if c.e == nil {
		return TestResult{}, errNotStarted
	}
	dir := filepath.Clean(c.s.SavePath)
	if c.s.SavePath == "" || !filepath.IsAbs(dir) {
		return TestResult{}, i18n.New("choose a download folder")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return TestResult{}, i18n.Errorf("download folder not usable: %w", err)
	}
	f, err := os.CreateTemp(dir, ".cinearr-test-*")
	if err != nil {
		return TestResult{}, i18n.Errorf("download folder not writable: %w", err)
	}
	f.Close()
	os.Remove(f.Name())
	res := TestResult{Version: i18n.T("ready")}
	port := c.s.Port
	if port <= 0 {
		port = DefaultPort
	}
	if c.e.Port() != port {
		if ln, err := net.Listen("tcp", ":"+strconv.Itoa(port)); err != nil {
			res.Warning = i18n.Tf("port %d is already in use by another program: other peers cannot connect to Cinearr", port)
		} else {
			ln.Close()
		}
	}
	return res, nil
}

func (c *builtin) Add(ctx context.Context, r AddRequest) error {
	if c.e == nil {
		return errNotStarted
	}
	o := bt.AddOptions{SavePath: c.s.SavePath, Sequential: c.s.Sequential, Labels: r.Labels, Private: r.Private}
	var err error
	if len(r.File) > 0 {
		_, err = c.e.AddTorrent(r.File, o)
	} else {
		_, err = c.e.AddMagnet(r.Magnet, o)
	}
	return err
}

func (c *builtin) Torrents(ctx context.Context, hashes []string) ([]Torrent, error) {
	if c.e == nil {
		return nil, errNotStarted
	}
	var out []Torrent
	for _, h := range hashes {
		st, ok := c.e.Get(h)
		if !ok {
			continue
		}
		t := Torrent{Hash: st.Hash, Name: st.Name, Size: st.Size, Progress: st.Progress, DlSpeed: st.DownRate, ETA: st.ETA,
			Seeds: st.Seeds, Peers: st.Peers - st.Seeds, SwarmSeeds: st.SwarmSeeds, SwarmPeers: st.SwarmPeers, UpSpeed: st.UpRate, Uploaded: st.Uploaded, Ratio: st.Ratio,
			Completed: st.Done, SeedingDone: st.SeedingDone, ContentPath: st.ContentPath, Message: st.Error, State: st.State}
		switch st.State {
		case bt.StateDownloading, bt.StateStalled, bt.StateMetadata, bt.StateQueued, bt.StatePaused:
			t.Status = st.State
		case bt.StateChecking:
			t.Status = "queued"
		case bt.StateError:
			t.Status = "error"
		default:
			t.Status = "completed"
		}
		out = append(out, t)
	}
	return out, nil
}

func (c *builtin) Files(ctx context.Context, hash string) ([]File, error) {
	if c.e == nil {
		return nil, errNotStarted
	}
	files, err := c.e.Files(hash)
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(files))
	for _, f := range files {
		out = append(out, File{Path: f.Path, Size: f.Length})
	}
	return out, nil
}

func (c *builtin) Trackers(ctx context.Context, hash string) ([]Tracker, error) {
	if c.e == nil {
		return nil, errNotStarted
	}
	list, err := c.e.Trackers(hash)
	if err != nil {
		return nil, err
	}
	var out []Tracker
	for _, t := range list {
		x := newTracker(t.URL, TrackerWaiting)
		switch {
		case t.Error != "":
			x.Status, x.Message = TrackerError, t.Error
		case t.Answered:
			x.Status = TrackerWorking
		}
		if t.Answered {
			x.Seeds, x.Peers = t.Seeds, t.Peers
		}
		out = append(out, x)
	}
	return append(out, c.dht(hash)), nil
}

// dht is the DHT, shown among the trackers of a torrent.
func (c *builtin) dht(hash string) Tracker {
	x := Tracker{Site: "DHT", Status: TrackerUnused, Seeds: Unknown, Peers: Unknown}
	state, peers, _ := c.e.TorrentDHT(hash)
	switch state {
	case bt.DHTWorking:
		x.Status, x.Peers = TrackerWorking, peers
	case bt.DHTWaiting:
		x.Status = TrackerWaiting
	case bt.DHTPrivate:
		x.Message = i18n.T("private torrent")
	case bt.DHTProxy:
		x.Message = i18n.T("the downloads go through the proxy (VPN)")
	case bt.DHTOff:
		x.Message = i18n.T("turned off in Settings › Torrent client")
	}
	return x
}

func (c *builtin) Remove(ctx context.Context, hash string, deleteData bool) error {
	if c.e == nil {
		return errNotStarted
	}
	if err := c.e.Remove(hash, deleteData, c.keep); err != nil && !errors.Is(err, bt.ErrUnknown) {
		return err
	}
	return nil
}

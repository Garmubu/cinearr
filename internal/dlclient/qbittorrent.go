package dlclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
)

// qbittorrent drives qBittorrent by its Web API v2 (port of Radarr's
// QBittorrent and QBittorrentProxyV2).
type qbittorrent struct {
	s        Settings
	http     *http.Client
	mu       sync.Mutex
	authed   bool
	prepared bool
	apiVer   string
}

func newQBittorrent(s Settings) *qbittorrent {
	jar, _ := cookiejar.New(nil)
	return &qbittorrent{s: s, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

func (c *qbittorrent) Name() string { return "qBittorrent" }

// errQBitAuth is returned when the credentials are refused.
var errQBitAuth error = qbitAuth{}

type qbitAuth struct{}

func (qbitAuth) Error() string { return i18n.T("qBittorrent refused the credentials") }

func (c *qbittorrent) base() string { return strings.TrimRight(c.s.URL, "/") }

func (c *qbittorrent) login(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authed {
		return nil
	}
	form := url.Values{"username": {c.s.Username}, "password": {c.s.Password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.base())
	resp, err := c.http.Do(req)
	if err != nil {
		return unreachable("qBittorrent", c.base(), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return i18n.New("qBittorrent temporarily banned this address after too many failed logins")
	case resp.StatusCode == http.StatusUnauthorized:
		return errQBitAuth
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return i18n.Errorf("qBittorrent: login refused (HTTP %d)", resp.StatusCode)
	}
	// success is "200 Ok." on older versions and "204 No Content" on recent
	// ones; Radarr likewise accepts any 2xx with an empty body
	if t := strings.TrimSpace(string(body)); t != "" && t != "Ok." {
		return errQBitAuth
	}
	c.authed = true
	return nil
}

// do sends a request, logging in (again) when needed.
func (c *qbittorrent) do(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	var payload []byte
	if body != nil {
		b, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		payload = b
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.login(ctx); err != nil {
			return nil, err
		}
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
		if err != nil {
			return nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.Header.Set("Referer", c.base())
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, unreachable("qBittorrent", c.base(), err)
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusForbidden && attempt == 0 {
			c.mu.Lock()
			c.authed = false
			c.mu.Unlock()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, fmt.Errorf("qBittorrent %s : HTTP %d %s", path, resp.StatusCode, strings.TrimSpace(string(data)))
		}
		return data, nil
	}
	return nil, errQBitAuth
}

// get reads the JSON answer of an address into out.
func (c *qbittorrent) get(ctx context.Context, path string, out any) error {
	b, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c *qbittorrent) postForm(ctx context.Context, path string, form url.Values) ([]byte, error) {
	return c.do(ctx, http.MethodPost, path, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
}

func (c *qbittorrent) webAPIVersion(ctx context.Context) string {
	if c.apiVer != "" {
		return c.apiVer
	}
	b, err := c.do(ctx, http.MethodGet, "/api/v2/app/webapiVersion", nil, "")
	if err == nil {
		c.apiVer = strings.TrimSpace(string(b))
	}
	return c.apiVer
}

// apiAtLeast compares dotted versions.
func apiAtLeast(v string, major, minor int) bool {
	var a, b int
	fmt.Sscanf(v, "%d.%d", &a, &b)
	return a > major || (a == major && b >= minor)
}

// ensureCategory creates a category if missing, with its folder if any.
func (c *qbittorrent) ensureCategory(ctx context.Context, name, savePath string) error {
	b, err := c.do(ctx, http.MethodGet, "/api/v2/torrents/categories", nil, "")
	if err != nil {
		return err
	}
	var cats map[string]any
	_ = json.Unmarshal(b, &cats)
	if _, ok := cats[name]; ok {
		return nil
	}
	form := url.Values{"category": {name}}
	if savePath != "" {
		form.Set("savePath", savePath)
	}
	_, err = c.postForm(ctx, "/api/v2/torrents/createCategory", form)
	return err
}

// recheck checks the data of a torrent again.
func (c *qbittorrent) recheck(ctx context.Context, hash string) error {
	_, err := c.postForm(ctx, "/api/v2/torrents/recheck", url.Values{"hashes": {strings.ToLower(hash)}})
	return err
}

// start resumes a stopped torrent ("resume" before Web API 2.11).
func (c *qbittorrent) start(ctx context.Context, hash string) error {
	path := "/api/v2/torrents/resume"
	if apiAtLeast(c.webAPIVersion(ctx), 2, 11) {
		path = "/api/v2/torrents/start"
	}
	_, err := c.postForm(ctx, path, url.Values{"hashes": {strings.ToLower(hash)}})
	return err
}

func (c *qbittorrent) Test(ctx context.Context) (TestResult, error) {
	v, err := c.do(ctx, http.MethodGet, "/api/v2/app/version", nil, "")
	if err != nil {
		return TestResult{}, err
	}
	res := TestResult{Version: strings.TrimSpace(string(v))}
	if err := c.ensureCategory(ctx, c.s.Category, c.s.SavePath); err != nil {
		res.Warning = i18n.Tf("category not created: %v", err)
	} else {
		c.mu.Lock()
		c.prepared = true
		c.mu.Unlock()
	}
	return res, nil
}

func (c *qbittorrent) prepare(ctx context.Context) error {
	c.mu.Lock()
	done := c.prepared
	c.mu.Unlock()
	if done {
		return nil
	}
	_, err := c.Test(ctx)
	return err
}

func (c *qbittorrent) Add(ctx context.Context, r AddRequest) error {
	if err := c.prepare(ctx); err != nil {
		return err
	}
	fields := [][2]string{{"category", c.s.Category}, {"savepath", c.s.SavePath}, {"tags", strings.Join(r.tags(), ",")}}
	if c.s.Sequential {
		fields = append(fields, [2]string{"sequentialDownload", "true"}, [2]string{"firstLastPiecePrio", "true"})
	}
	return c.add(ctx, r, false, fields)
}

// add uploads a .torrent file or sends a magnet link, with the fields set
// among those given, then those of every addition.
func (c *qbittorrent) add(ctx context.Context, r AddRequest, paused bool, fields [][2]string) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	refused := "qBittorrent refused the magnet link (already there?)"
	if len(r.File) > 0 {
		refused = "qBittorrent refused the .torrent file (already there?)"
		fw, err := w.CreateFormFile("torrents", r.FileName)
		if err != nil {
			return err
		}
		_, _ = fw.Write(r.File)
	} else {
		_ = w.WriteField("urls", r.Magnet)
	}
	param := "paused"
	if apiAtLeast(c.webAPIVersion(ctx), 2, 11) {
		param = "stopped"
	}
	fields = append(fields, [2]string{param, fmt.Sprint(paused)})
	if c.s.RatioLimit != 0 {
		fields = append(fields, [2]string{"ratioLimit", fmt.Sprint(c.s.RatioLimit)})
	}
	if c.s.SeedingTimeLimit != 0 {
		fields = append(fields, [2]string{"seedingTimeLimit", fmt.Sprint(c.s.SeedingTimeLimit)})
	}
	for _, f := range fields {
		if f[1] != "" {
			_ = w.WriteField(f[0], f[1])
		}
	}
	w.Close()
	b, err := c.do(ctx, http.MethodPost, "/api/v2/torrents/add", &buf, w.FormDataContentType())
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(b)) == "Fails." {
		return i18n.New(refused)
	}
	return nil
}

func (c *qbittorrent) Torrents(ctx context.Context, hashes []string) ([]Torrent, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	var list []struct {
		Hash          string  `json:"hash"`
		Name          string  `json:"name"`
		Size          int64   `json:"size"`
		Progress      float64 `json:"progress"`
		DlSpeed       int64   `json:"dlspeed"`
		UpSpeed       int64   `json:"upspeed"`
		Uploaded      *int64  `json:"uploaded"`
		ETA           int64   `json:"eta"`
		State         string  `json:"state"`
		SavePath      string  `json:"save_path"`
		ContentPath   string  `json:"content_path"`
		Ratio         float64 `json:"ratio"`
		NumSeeds      int     `json:"num_seeds"`      // connected
		NumLeechs     int     `json:"num_leechs"`     // connected
		NumComplete   int     `json:"num_complete"`   // seeds of the swarm, -1 unknown
		NumIncomplete int     `json:"num_incomplete"` // other peers of the swarm, -1 unknown
	}
	q := url.Values{"hashes": {strings.ToLower(strings.Join(hashes, "|"))}}
	if err := c.get(ctx, "/api/v2/torrents/info?"+q.Encode(), &list); err != nil {
		return nil, err
	}
	out := make([]Torrent, 0, len(list))
	for _, t := range list {
		status, completed := qbitStatus(t.State)
		content := t.ContentPath
		if content == "" {
			content = JoinRemote(t.SavePath, t.Name)
		}
		eta := t.ETA
		if eta >= 8640000 { // qBittorrent's "infinity"
			eta = -1
		}
		out = append(out, Torrent{
			Hash: strings.ToUpper(t.Hash), Name: t.Name, Size: t.Size, Progress: t.Progress, DlSpeed: t.DlSpeed, ETA: eta,
			Seeds: t.NumSeeds, Peers: known(t.NumLeechs), SwarmSeeds: known(t.NumComplete), SwarmPeers: known(t.NumIncomplete),
			UpSpeed: t.UpSpeed, Uploaded: given(t.Uploaded), Status: status, Completed: completed,
			SeedingDone: t.State == "pausedUP" || t.State == "stoppedUP",
			ContentPath: content, Shared: strings.TrimRight(content, `/\`) == strings.TrimRight(t.SavePath, `/\`),
			State: t.State, Ratio: known(t.Ratio),
		})
	}
	return out, nil
}

func (c *qbittorrent) Trackers(ctx context.Context, hash string) ([]Tracker, error) {
	var list []struct {
		URL       string `json:"url"`
		Status    int    `json:"status"` // 1 not contacted, 2 working, 3 updating, 4 and more failed
		NumSeeds  int    `json:"num_seeds"`
		NumLeechs int    `json:"num_leeches"`
		Msg       string `json:"msg"`
	}
	if err := c.get(ctx, "/api/v2/torrents/trackers?hash="+strings.ToLower(hash), &list); err != nil {
		return nil, err
	}
	var out []Tracker
	for _, t := range list {
		if strings.HasPrefix(t.URL, "**") {
			continue // "** [DHT] **", PeX, LSD
		}
		x := newTracker(t.URL, "")
		switch {
		case t.Status == 1:
			x.Status = TrackerWaiting
		case t.Status == 2 || t.Status == 3:
			x.Status = TrackerWorking
		case t.Status >= 4:
			x.Status, x.Message = TrackerError, diag.RedactLinks(t.Msg)
		}
		x.Seeds, x.Peers = known(t.NumSeeds), known(t.NumLeechs)
		out = append(out, x)
	}
	return out, nil
}

func (c *qbittorrent) Files(ctx context.Context, hash string) ([]File, error) {
	var list []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := c.get(ctx, "/api/v2/torrents/files?hash="+strings.ToLower(hash), &list); err != nil {
		return nil, err
	}
	out := make([]File, len(list))
	for i, f := range list {
		out[i] = File{Path: f.Name, Size: f.Size}
	}
	return out, nil
}

func (c *qbittorrent) Remove(ctx context.Context, hash string, deleteData bool) error {
	_, err := c.postForm(ctx, "/api/v2/torrents/delete", url.Values{"hashes": {strings.ToLower(hash)}, "deleteFiles": {fmt.Sprint(deleteData)}})
	return err
}

// qbitStatus maps qBittorrent states like Radarr's QBittorrent.GetItems.
func qbitStatus(state string) (status string, completed bool) {
	switch state {
	case "error", "missingFiles":
		return "error", false
	case "stoppedDL", "pausedDL":
		return "paused", false
	case "queuedDL", "checkingDL", "checkingUP", "checkingResumeData", "moving":
		return "queued", false
	case "pausedUP", "stoppedUP", "uploading", "stalledUP", "queuedUP", "forcedUP":
		return "completed", true
	case "stalledDL":
		return "stalled", false
	case "metaDL", "forcedMetaDL":
		return "metadata", false
	}
	return "downloading", false
}

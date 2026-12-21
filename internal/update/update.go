// Package update finds the latest published version of Cinearr on GitHub,
// downloads and checks a file of that release, and closes the running
// Cinearr before an update. It is used by the updater (update.exe) and by
// the "Check for updates" button of the settings.
//
// Two channels: stable (X.Y.Z, the latest release of GitHub) and beta
// (X.Y.Z_N, the pre-releases: build N of the future X.Y.Z). The order is
// 0.9.0_1 < 0.9.0_2 < 0.9.0 < 0.9.1_1 < 0.9.1. A stable installation is
// never offered a beta, and a beta installation only newer betas.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/i18n"
)

var (
	// Version is the version of this build ("0.2.0"; "dev" for a local build).
	Version = "dev"
	// Repo is the GitHub repository of the releases ("owner/name"), set by
	// the release workflow.
	Repo = ""
	// APIBase is GitHub's API (tests).
	APIBase = "https://api.github.com"
)

var client = &http.Client{Timeout: 60 * time.Second}

// Release is a published version.
type Release struct {
	Tag        string  `json:"tag_name"`
	URL        string  `json:"html_url"`
	Notes      string  `json:"body"`
	Prerelease bool    `json:"prerelease"`
	Draft      bool    `json:"draft"`
	Assets     []Asset `json:"assets"`
}

// The update channels.
const (
	Stable = "stable"
	Beta   = "beta"
)

// ErrNoBeta is returned by LatestFor when no beta is published.
var ErrNoBeta = errors.New("no beta")

// IsBeta reports whether a version is a beta (X.Y.Z_N).
func IsBeta(v string) bool {
	p, ok := parse(v)
	return ok && p.beta
}

// Channel is the channel of an installation: the one chosen in the
// settings, otherwise beta for a beta version and stable for the others.
func Channel(setting, current string) string {
	switch setting {
	case Stable, Beta:
		return setting
	}
	if IsBeta(current) {
		return Beta
	}
	return Stable
}

// Asset is a file of a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Version returns the version number of the release ("0.2.0").
func (r Release) Version() string { return strings.TrimPrefix(r.Tag, "v") }

// Asset returns the file of the release named name.
func (r Release) Asset(name string) *Asset {
	for i := range r.Assets {
		if strings.EqualFold(r.Assets[i].Name, name) {
			return &r.Assets[i]
		}
	}
	return nil
}

// SetupName is the name of the Windows installer of a version.
func SetupName(version string) string { return "Cinearr-Setup-" + version + ".exe" }

// Latest returns the latest stable release (GitHub's latest release, which
// is never a pre-release).
func Latest(ctx context.Context) (*Release, error) {
	var r Release
	if err := get(ctx, "/releases/latest", &r); err != nil {
		return nil, err
	}
	if _, ok := parse(r.Version()); !ok {
		return nil, i18n.Errorf("unexpected version number: %s", r.Tag)
	}
	return &r, nil
}

// LatestFor returns the latest release of a channel: the latest stable, or
// the highest beta among the pre-releases (ErrNoBeta when there is none).
func LatestFor(ctx context.Context, channel string) (*Release, error) {
	if channel != Beta {
		return Latest(ctx)
	}
	var list []Release
	if err := get(ctx, "/releases?per_page=50", &list); err != nil {
		return nil, err
	}
	if r := LatestBeta(list); r != nil {
		return r, nil
	}
	return nil, ErrNoBeta
}

// Check returns the latest release of a channel and whether it is to be
// offered to current: only when it is newer, so that a stable installation
// never sees a beta and a beta installation only newer betas. No beta
// published is not an error (nil, false).
func Check(ctx context.Context, channel, current string) (*Release, bool, error) {
	r, err := LatestFor(ctx, channel)
	if errors.Is(err, ErrNoBeta) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return r, Newer(r.Version(), current), nil
}

// LatestBeta is the highest beta of a list of releases: published
// pre-releases numbered X.Y.Z_N.
func LatestBeta(list []Release) *Release {
	var best *Release
	for i := range list {
		r := &list[i]
		if !r.Prerelease || r.Draft || !IsBeta(r.Version()) {
			continue
		}
		if best == nil || Newer(r.Version(), best.Version()) {
			best = r
		}
	}
	return best
}

// get reads an answer of the API of the releases of Repo.
func get(ctx context.Context, path string, v any) error {
	if Repo == "" {
		return i18n.New("this build does not know where its updates are published (local build)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, APIBase+"/repos/"+Repo+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Cinearr/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return diag.Quiet(i18n.T("GitHub cannot be reached"), err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return i18n.New("no version has been published yet")
	case resp.StatusCode != http.StatusOK:
		return i18n.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
}

// version is a parsed version number: X.Y.Z, or the beta X.Y.Z_N.
type version struct {
	n     [3]int
	build int
	beta  bool
}

// parse reads "1.2.3" or "1.2.3_4" (a "v" and a "-suffix" are ignored).
func parse(v string) (version, bool) {
	var out version
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	if base, build, ok := strings.Cut(v, "_"); ok {
		n, err := strconv.Atoi(build)
		if err != nil || n < 1 || build != strconv.Itoa(n) {
			return out, false
		}
		v, out.build, out.beta = base, n, true
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out.n[i] = n
	}
	return out, true
}

// compare orders two versions: a stable comes after all its betas.
func compare(a, b version) int {
	for i := range a.n {
		if a.n[i] != b.n[i] {
			return a.n[i] - b.n[i]
		}
	}
	switch {
	case a.beta && !b.beta:
		return -1
	case !a.beta && b.beta:
		return 1
	}
	return a.build - b.build
}

// Newer reports whether version latest comes after current. A local build
// ("dev") is never offered an update.
func Newer(latest, current string) bool {
	l, ok1 := parse(latest)
	c, ok2 := parse(current)
	return ok1 && ok2 && compare(l, c) > 0
}

// Valid reports whether v is a version number (X.Y.Z or X.Y.Z_N).
func Valid(v string) bool {
	_, ok := parse(v)
	return ok
}

// Checksum returns the SHA-256 of a file of the release, read from its
// checksums.txt.
func Checksum(ctx context.Context, r Release, name string) (string, error) {
	a := r.Asset("checksums.txt")
	if a == nil {
		return "", i18n.New("the release has no checksums.txt: the download cannot be checked")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", i18n.Errorf("%s is missing from checksums.txt", name)
}

// Download saves a file of the release to dest and checks its SHA-256.
func Download(ctx context.Context, a Asset, sha, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
	if err != nil {
		return i18n.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return i18n.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 1<<30))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dest)
		return i18n.Errorf("download interrupted: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, sha) {
		_ = os.Remove(dest)
		return i18n.Errorf("wrong checksum for %s: corrupted or modified file", a.Name)
	}
	return nil
}

// DataDir is the data folder of an installation: "data" next to the
// program in portable mode, otherwise the per-user folder.
func DataDir(installDir string) string {
	if st, err := os.Stat(filepath.Join(installDir, "data")); err == nil && st.IsDir() {
		return filepath.Join(installDir, "data")
	}
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "Cinearr")
	}
	return ""
}

// settings reads the port and the language of the interface.
func settings(dataDir string) (port int, lang string) {
	var s struct {
		Port       int    `json:"port"`
		UILanguage string `json:"uiLanguage"`
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, "settings.json")); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Port == 0 {
		s.Port = 7979
	}
	return s.Port, s.UILanguage
}

// UseLanguage sets the language of the messages to the one of the
// interface of Cinearr.
func UseLanguage(dataDir string) {
	if _, lang := settings(dataDir); lang != "" {
		i18n.SetLanguage(lang)
	}
}

// QuitRunning asks a running Cinearr to stop and waits for it (true when it
// was running).
func QuitRunning(dataDir string) bool {
	port, _ := settings(dataDir)
	base := fmt.Sprintf("http://127.0.0.1:%d/api/", port)
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(base + "ping")
	if err != nil {
		return false
	}
	resp.Body.Close()
	req, _ := http.NewRequest(http.MethodPost, base+"quit", nil)
	req.Header.Set("X-Cinearr", "1")
	if resp, err := c.Do(req); err == nil {
		resp.Body.Close()
	}
	for i := 0; i < 40; i++ {
		time.Sleep(250 * time.Millisecond)
		resp, err := c.Get(base + "ping")
		if err != nil {
			return true
		}
		resp.Body.Close()
	}
	return true
}

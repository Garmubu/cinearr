package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"cinearr/internal/desktop"
	"cinearr/internal/i18n"
	"cinearr/internal/update"
)

// updater returns update.exe when Cinearr was installed with the Windows
// installer.
func updater() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), "update.exe")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// channel is the update channel of this installation (update.Channel).
func (s *Server) channel() string {
	return update.Channel(s.App.Store.Settings().UpdateChannel, Version)
}

// checkUpdate compares this version with the latest release of its
// channel: a stable installation is never offered a beta, a beta
// installation only newer betas.
func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	channel := s.channel()
	rel, newer, err := update.Check(ctx, channel, Version)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"current": Version, "channel": channel, "newer": newer, "installer": updater() != "" && !s.Docker}
	if rel != nil {
		out["latest"], out["url"] = rel.Version(), rel.URL
	}
	return out, nil
}

// runUpdate starts update.exe on the channel of this installation; it asks
// before updating and closes Cinearr itself. Before a first beta, the data
// files are copied (store.Backup).
func (s *Server) runUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	channel := s.channel()
	if channel == update.Beta && !update.IsBeta(Version) {
		if err := s.backup(); err != nil {
			return nil, err
		}
	}
	return nil, s.startUpdater(channel, false)
}

func (s *Server) startUpdater(channel string, downgrade bool) error {
	p := updater()
	if p == "" || s.Docker {
		return i18n.New("automatic update is only available for the version installed with the Windows installer")
	}
	args := []string{"-channel", channel}
	if downgrade {
		args = append(args, "-allow-downgrade")
	}
	cmd := exec.Command(p, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	desktop.BringToFront(cmd.Process.Pid)
	return nil
}

// backup copies the data files before an update that could make them
// unreadable (a first beta, an older version).
func (s *Server) backup() error {
	dir, err := s.App.Store.Backup(Version)
	if err != nil {
		return i18n.Errorf("the data could not be backed up, nothing was installed: %v", err)
	}
	s.App.Log.Printf("[update] data backed up in %s", dir)
	return nil
}

// channelTarget is what a change of channel installs: the latest release
// of the channel when it is to be installed (none, for instance with no
// newer beta), and whether it is older than the running version.
type channelTarget struct {
	Channel   string `json:"channel"`
	Current   string `json:"current"`
	Latest    string `json:"latest,omitempty"`
	URL       string `json:"url,omitempty"`
	Install   bool   `json:"install"`   // a version is to be installed
	Downgrade bool   `json:"downgrade"` // older than the running one
	Installer bool   `json:"installer"` // update.exe installs it
	Docker    bool   `json:"docker"`    // a new image instead
	Image     string `json:"image,omitempty"`
}

// target finds what a change to channel installs. To the beta: the latest
// beta, when it is newer. Back to the stable: the latest stable, even when
// it is older than the running beta.
func (s *Server) target(ctx context.Context, channel string) (channelTarget, error) {
	t := channelTarget{Channel: channel, Current: Version, Installer: updater() != "" && !s.Docker, Docker: s.Docker}
	t.Image = "ghcr.io/garmubu/cinearr:latest"
	if channel == update.Beta {
		t.Image = "ghcr.io/garmubu/cinearr:beta"
	}
	rel, err := update.LatestFor(ctx, channel)
	if errors.Is(err, update.ErrNoBeta) {
		return t, nil
	}
	if err != nil {
		return t, err
	}
	t.Latest, t.URL = rel.Version(), rel.URL
	switch {
	case update.Newer(rel.Version(), Version):
		t.Install = true
	case channel == update.Stable && update.Newer(Version, rel.Version()):
		t.Install, t.Downgrade = true, true
	}
	return t, nil
}

func validChannel(r *http.Request) (string, error) {
	c := r.URL.Query().Get("channel")
	if c != update.Stable && c != update.Beta {
		return "", i18n.New("unknown update channel")
	}
	return c, nil
}

// updateTarget tells the interface what a change of channel would install,
// for its confirmation.
func (s *Server) updateTarget(w http.ResponseWriter, r *http.Request) (any, error) {
	channel, err := validChannel(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	return s.target(ctx, channel)
}

// changeChannel saves the new channel and, with the Windows installer,
// installs the latest version of that channel (after a backup of the data
// before a first beta or an older version). Elsewhere it says what to
// install by hand. When GitHub cannot be reached, nothing changes.
func (s *Server) changeChannel(w http.ResponseWriter, r *http.Request) (any, error) {
	channel, err := validChannel(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	t, err := s.target(ctx, channel)
	if err != nil {
		return nil, err
	}
	st := s.App.Store.Settings()
	st.UpdateChannel = channel
	if err := s.App.Store.SaveSettings(st); err != nil {
		return nil, err
	}
	s.notice.reset()
	s.App.Log.Printf("[update] channel %s", channel)
	if !t.Install {
		return t, nil
	}
	// the backup also before an installation by hand (archive, Docker)
	if t.Downgrade || channel == update.Beta && !update.IsBeta(Version) {
		if err := s.backup(); err != nil {
			return nil, err
		}
	}
	if !t.Installer {
		return t, nil
	}
	return t, s.startUpdater(channel, t.Downgrade)
}

// notice is the last answer of GitHub for the update notice.
type notice struct {
	mu      sync.Mutex
	at      time.Time
	channel string
	latest  string
	newer   bool
}

// reset makes the next notice ask GitHub again (the channel changed).
func (n *notice) reset() {
	n.mu.Lock()
	n.at = time.Time{}
	n.mu.Unlock()
}

// updateNotice tells the interface, when it starts, whether a newer version
// is published, to offer it in a small window. It never fails (GitHub out
// of reach, local build: nothing to offer), asks GitHub at most every 12
// hours (the interface may be reloaded) and not at all when the user
// turned the notice off.
func (s *Server) updateNotice(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.App.Store.Settings().UpdateNotice || update.Repo == "" {
		return map[string]any{"newer": false}, nil
	}
	n := &s.notice
	channel := s.channel()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.at.IsZero() || time.Since(n.at) > 12*time.Hour || n.channel != channel {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		n.at, n.channel, n.latest, n.newer = time.Now(), channel, "", false
		if rel, newer, err := update.Check(ctx, channel, Version); err != nil {
			s.App.Log.Printf("[update] latest version not known: %v", err)
		} else if rel != nil {
			n.latest, n.newer = rel.Version(), newer
		}
	}
	return map[string]any{"newer": n.newer, "latest": n.latest, "beta": channel == update.Beta}, nil
}

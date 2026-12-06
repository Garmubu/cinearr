package api

import (
	"context"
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

// checkUpdate compares this version with the latest release.
func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rel, err := update.Latest(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"current": Version, "latest": rel.Version(), "newer": update.Newer(rel.Version(), Version),
		"url": rel.URL, "installer": updater() != ""}, nil
}

// runUpdate starts update.exe, which asks before updating and closes
// Cinearr itself.
func (s *Server) runUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	p := updater()
	if p == "" {
		return nil, i18n.New("automatic update is only available for the version installed with the Windows installer")
	}
	cmd := exec.Command(p)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	desktop.BringToFront(cmd.Process.Pid)
	return nil, nil
}

// notice is the last answer of GitHub for the update notice.
type notice struct {
	mu     sync.Mutex
	at     time.Time
	latest string
	newer  bool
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
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.at.IsZero() || time.Since(n.at) > 12*time.Hour {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		n.at, n.latest, n.newer = time.Now(), "", false
		if rel, err := update.Latest(ctx); err != nil {
			s.App.Log.Printf("[update] latest version not known: %v", err)
		} else {
			n.latest, n.newer = rel.Version(), update.Newer(rel.Version(), Version)
		}
	}
	return map[string]any{"newer": n.newer, "latest": n.latest}, nil
}

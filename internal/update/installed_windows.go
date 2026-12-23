package update

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"cinearr/internal/i18n"
)

// The installation that update.exe and uninstall.exe work on: its data
// folder, its language, and the running Cinearr to stop first.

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

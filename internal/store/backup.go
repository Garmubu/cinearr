package store

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// BackupsDir is the folder of the backups, in the data folder.
const BackupsDir = "backups"

// KeptBackups is the number of backups kept.
const KeptBackups = 5

// Backup copies the data files (settings, library, series, history,
// blocklist, lists, account, state of the integrated client and its
// .torrent files) into backups/YYYY-MM-DD-HHMM-<version>/ of the data
// folder, before an update that could leave them unreadable (a first beta,
// a return to an older version). Caches, logs and the window profile are
// left out. The KeptBackups latest backups are kept. It returns the folder.
func (s *Store) Backup(version string) (string, error) {
	s.mu.RLock() // no save while copying
	defer s.mu.RUnlock()
	root := filepath.Join(s.dir, BackupsDir)
	name := time.Now().Format("2006-01-02-1504") + "-" + safeName(version)
	dest := filepath.Join(root, name)
	for i := 2; ; i++ { // two backups in the same minute
		if _, err := os.Stat(dest); os.IsNotExist(err) {
			break
		}
		dest = filepath.Join(root, fmt.Sprintf("%s-%d", name, i))
	}
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return "", err
	}
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.json"))
	for _, pattern := range []string{"state.json", "*.torrent"} {
		more, _ := filepath.Glob(filepath.Join(s.dir, "torrents", pattern))
		files = append(files, more...)
	}
	for _, f := range files {
		rel, err := filepath.Rel(s.dir, f)
		if err != nil {
			continue
		}
		if err := copyFile(f, filepath.Join(dest, rel)); err != nil {
			return "", fmt.Errorf("backup of %s: %w", rel, err)
		}
	}
	pruneBackups(root)
	return dest, nil
}

// Backups lists the backups, from the oldest to the newest.
func (s *Store) Backups() []string {
	return backupNames(filepath.Join(s.dir, BackupsDir))
}

func backupNames(root string) []string {
	entries, _ := os.ReadDir(root)
	var names []string
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) > 15 && e.Name()[4] == '-' {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names) // the names begin with the date
	return names
}

// pruneBackups removes the oldest backups beyond KeptBackups (only the
// folders made by Backup, never anything else of the folder).
func pruneBackups(root string) {
	names := backupNames(root)
	for len(names) > KeptBackups {
		_ = os.RemoveAll(filepath.Join(root, names[0]))
		names = names[1:]
	}
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, s)
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

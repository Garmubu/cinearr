package update

import (
	"os"
	"path/filepath"
	"testing"
)

// The Cinearr player goes with a return to a version that does not have it,
// and only then; nothing else of the folder is touched.
func TestRemovePlayer(t *testing.T) {
	for version, kept := range map[string]bool{"0.8.0": false, "0.9.0_1": false, "0.9.0_2": true, "0.9.0_3": true, "0.9.0": true, "dev": true} {
		dir := t.TempDir()
		_ = os.MkdirAll(filepath.Join(dir, "player", "config"), 0o755)
		_ = os.WriteFile(filepath.Join(dir, "cinearr.exe"), nil, 0o644)
		RemovePlayer(dir, version)
		if _, err := os.Stat(filepath.Join(dir, "player")); (err == nil) != kept {
			t.Errorf("%s: player kept = %v", version, err == nil)
		}
		if _, err := os.Stat(filepath.Join(dir, "cinearr.exe")); err != nil {
			t.Errorf("%s: cinearr.exe removed", version)
		}
	}
}

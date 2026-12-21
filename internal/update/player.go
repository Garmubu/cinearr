package update

import (
	"os"
	"path/filepath"
)

// firstWithPlayer is the first version installed with the Cinearr player.
const firstWithPlayer = "0.9.0_2"

// RemovePlayer removes the Cinearr player from the installation folder once
// a version older than it was installed there: the installer of that version
// does not know the folder and would leave it.
func RemovePlayer(installDir, version string) {
	if installDir == "" || !Newer(firstWithPlayer, version) {
		return
	}
	_ = os.RemoveAll(filepath.Join(installDir, "player"))
}

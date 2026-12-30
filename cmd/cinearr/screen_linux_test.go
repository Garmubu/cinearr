package main

import "path/filepath"

// shown counts the windows of the false browser.
func (c *computer) shown() int {
	files, _ := filepath.Glob(filepath.Join(c.windows, "window-*"))
	return len(files)
}

// Package icons holds the logo of Cinearr drawn by the application itself
// (Windows: the window, and the one shown while it is being prepared).
package icons

import _ "embed"

// PNG is the logo, 128 pixels wide.
//
//go:embed icon-128.png
var PNG []byte

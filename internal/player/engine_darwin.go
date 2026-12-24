package player

import (
	"strconv"
	"strings"
	"syscall"

	"cinearr/internal/i18n"
)

// macMinimum is the oldest macOS of the mpv archives of versions.env.
const macMinimum = 15

// engineProblem: the mpv the Cinearr player comes with needs a recent macOS.
var engineProblem = func() *problem {
	v, err := syscall.Sysctl("kern.osproductversion")
	major, _, _ := strings.Cut(v, ".")
	if n, e := strconv.Atoi(major); err == nil && e == nil && n < macMinimum {
		return &problem{why: i18n.Tf("The Cinearr player needs macOS %d or later.", macMinimum)}
	}
	return nil
}

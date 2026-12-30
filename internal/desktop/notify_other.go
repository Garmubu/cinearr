//go:build !windows

package desktop

import "errors"

// CanNotify reports whether the system shows the notifications of Cinearr:
// Windows only.
func CanNotify() bool { return false }

// Notify shows a notification.
func Notify(title, text string, clicked func()) error {
	return errors.New("no notification on this system")
}

// ShowPage shows a page of the interface in front.
func ShowPage(url string) { _ = OpenBrowser(url) }

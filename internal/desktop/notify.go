package desktop

import (
	"encoding/xml"
	"strings"
)

// notificationXML describes a notification of two lines, with the sound that
// the user chose in Windows. The texts come from TMDB: they are escaped.
func notificationXML(title, text string) string {
	var b strings.Builder
	b.WriteString(`<toast><visual><binding template="ToastGeneric">`)
	for _, s := range []string{title, text} {
		b.WriteString("<text>")
		_ = xml.EscapeText(&b, []byte(s))
		b.WriteString("</text>")
	}
	b.WriteString(`</binding></visual></toast>`)
	return b.String()
}

package app

import (
	"fmt"

	"cinearr/internal/diag"
	"cinearr/internal/dlclient"
	"cinearr/internal/i18n"
	"cinearr/internal/model"
)

// Notification tells the user that a download is in the library.
type Notification struct {
	Title string // the film, or the series with its episode or its season
	Text  string
	Page  string // the one a click opens: "#/movie/27205"
}

// announce shows a notification at the end of an import, when the user asked
// for it: once for a download, with the integrated client only. The import
// neither waits for it nor fails with it.
func (a *App) announce(title string, r Ref) {
	c := a.Store.Settings().Client
	if a.Notify == nil || c.Kind != dlclient.Builtin || !c.Notify {
		return
	}
	n := Notification{Title: title, Text: i18n.T("Ready to watch"), Page: fmt.Sprintf("#/movie/%d", r.Movie)}
	if r.isSeries() {
		n.Page = fmt.Sprintf("#/series/%d", r.Series)
	}
	diag.Go("notification", func() { a.Notify(n) })
}

// importedLabel names what the import of a download of a series brought: the
// episode or the season chosen, or only the episodes that are there.
func importedLabel(d model.SeriesDownload, imported []model.EpisodeKey) string {
	switch {
	case len(imported) < len(d.Episodes) || d.Label == "":
		return episodeLabel(imported)
	case d.Label == "Complete":
		return i18n.T("Complete series")
	}
	return d.Label
}

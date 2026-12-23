package crossseed

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ReportsFile is the file of the reports of the searches and of the
// searches to make again. Like FileName, it is created only when the
// cross-seed runs.
const ReportsFile = "crossseed-reports.json"

// KeptReports bounds the reports kept, the most recent ones.
const KeptReports = 200

// Outcomes of a search on a tracker (TrackerReport.Outcome).
const (
	Added    = "added"
	Present  = "present"  // the same torrent is already in the client
	NoResult = "none"     // the tracker found nothing
	Sizes    = "size"     // results, none of the size of the source
	Files    = "files"    // same size, other files
	Unsafe   = "unsafe"   // refused by the safety check
	Fetch    = "fetch"    // .torrent file not fetched or not readable
	NoLinks  = "links"    // hard links not made
	Data     = "data"     // other data, found by the check of the pieces
	Client   = "client"   // refused by the torrent client
	Failed   = "error"    // the search failed: it is made again later
	Origin   = "origin"   // skipped: the source comes from this tracker
	Recent   = "recent"   // skipped: searched less than SearchAgain ago
	Disabled = "disabled" // skipped: indexer turned off
)

// rank orders the outcomes of the candidates of a tracker: the report
// keeps the one that went the furthest.
var rank = []string{NoResult, Sizes, Fetch, Unsafe, Files, NoLinks, Client, Data, Present, Added}

// Reasons why nothing was searched (Report.Reason).
const (
	NoTracker   = "noTracker"   // no tracker ticked
	Unreachable = "unreachable" // the torrent client does not answer
	Absent      = "absent"      // the source is not in the client
	Incomplete  = "incomplete"  // the source is not complete
	Stopped     = "stopped"     // the source no longer seeds
)

// What started a search (Report.Kind).
const (
	KindImport  = "import"
	KindManual  = "manual"  // the button of the page
	KindCatchUp = "catchup" // the catch-up of the existing downloads
)

// TrackerReport is the result of a search on a tracker.
type TrackerReport struct {
	IndexerID string    `json:"indexerId"`
	Indexer   string    `json:"indexer"`
	Outcome   string    `json:"outcome"`
	Count     int       `json:"count,omitempty"`   // releases found
	Detail    string    `json:"detail,omitempty"`  // without secrets
	Searched  time.Time `json:"searched,omitzero"` // Recent: the last search
	NextTry   time.Time `json:"nextTry,omitzero"`  // Failed: not made again before
}

// Better records the outcome of a candidate when it went further than the
// ones before.
func (t *TrackerReport) Better(outcome, detail string) {
	if slices.Index(rank, outcome) > slices.Index(rank, t.Outcome) {
		t.Outcome, t.Detail = outcome, detail
	}
}

// Report is the result of the search of a source.
type Report struct {
	Date     time.Time       `json:"date"`
	Source   string          `json:"source"` // info-hash
	Kind     string          `json:"kind"`
	Movie    int             `json:"movie,omitempty"`
	Series   int             `json:"series,omitempty"`
	Season   int             `json:"season,omitempty"`
	Episode  int             `json:"episode,omitempty"`
	Title    string          `json:"title"`
	Reason   string          `json:"reason,omitempty"` // nothing searched
	Detail   string          `json:"detail,omitempty"`
	Trackers []TrackerReport `json:"trackers,omitempty"`
}

// Retry is a search that failed, to make again on its tracker.
type Retry struct {
	Source    string    `json:"source"`
	IndexerID string    `json:"indexerId"`
	Kind      string    `json:"kind"`
	Movie     int       `json:"movie,omitempty"`
	Series    int       `json:"series,omitempty"`
	Season    int       `json:"season,omitempty"`
	Episode   int       `json:"episode,omitempty"`
	Origin    string    `json:"origin,omitempty"` // indexer of the source
	Failures  int       `json:"failures"`
	At        time.Time `json:"at"`
}

// retryPeriods are the pauses before a failed search is made again, after
// each failure in a row.
var retryPeriods = []time.Duration{time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// Reports is the content of crossseed-reports.json.
type Reports struct {
	mu   sync.Mutex
	path string
	data reportsFile
}

type reportsFile struct {
	Reports []Report `json:"reports"` // the oldest first
	Retries []Retry  `json:"retries,omitempty"`
}

// OpenReports reads the reports of the data folder dir; a missing file is
// an empty list, and nothing is written until Save.
func OpenReports(dir string) (*Reports, error) {
	r := &Reports{path: filepath.Join(dir, ReportsFile)}
	b, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &r.data)
	}
	return r, err
}

// Save writes the reports atomically.
func (r *Reports) Save() error {
	r.mu.Lock()
	b, err := json.MarshalIndent(r.data, "", " ")
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return writeAtomic(r.path, b)
}

// List returns the reports, the most recent first.
func (r *Reports) List() []Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Report, 0, len(r.data.Reports))
	for _, x := range slices.Backward(r.data.Reports) {
		x.Trackers = slices.Clone(x.Trackers)
		out = append(out, x)
	}
	return out
}

// Add records a report and forgets the oldest beyond KeptReports.
func (r *Reports) Add(x Report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.add(x)
}

func (r *Reports) add(x Report) {
	r.data.Reports = append(r.data.Reports, x)
	if n := len(r.data.Reports) - KeptReports; n > 0 {
		r.data.Reports = slices.Delete(r.data.Reports, 0, n)
	}
}

// Merge records a search made again: its trackers replace theirs in the
// last report of the source, which becomes the most recent.
func (r *Reports) Merge(x Report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, old := range slices.Backward(r.data.Reports) {
		if !strings.EqualFold(old.Source, x.Source) || old.Reason != "" {
			continue
		}
		old.Date = x.Date
		old.Trackers = slices.Clone(old.Trackers)
		for _, t := range x.Trackers {
			at := slices.IndexFunc(old.Trackers, func(o TrackerReport) bool { return o.IndexerID == t.IndexerID })
			if at < 0 {
				old.Trackers = append(old.Trackers, t)
			} else {
				old.Trackers[at] = t
			}
		}
		r.data.Reports = slices.Delete(r.data.Reports, i, i+1)
		r.add(old)
		return
	}
	r.add(x)
}

func (r *Reports) retry(source, indexer string) int {
	return slices.IndexFunc(r.data.Retries, func(x Retry) bool {
		return x.IndexerID == indexer && strings.EqualFold(x.Source, source)
	})
}

// Retry plans a failed search again and returns when: after a pause that
// grows with the failures in a row, and never before notBefore (the end of
// the pause of a tracker that keeps failing).
func (r *Reports) Retry(x Retry, now, notBefore time.Time) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.retry(x.Source, x.IndexerID)
	if i >= 0 {
		x.Failures = r.data.Retries[i].Failures
	}
	x.At = now.Add(retryPeriods[min(x.Failures, len(retryPeriods)-1)])
	if x.At.Before(notBefore) {
		x.At = notBefore
	}
	x.Failures++
	if i >= 0 {
		r.data.Retries[i] = x
	} else {
		r.data.Retries = append(r.data.Retries, x)
	}
	return x.At
}

// Retries returns the searches to make again, the first due first.
func (r *Reports) Retries() []Retry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.data.Retries)
	slices.SortStableFunc(out, func(a, b Retry) int { return a.At.Compare(b.At) })
	return out
}

// Retrying reports a search of source on indexer to make again.
func (r *Reports) Retrying(source, indexer string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.retry(source, indexer) >= 0
}

// Forget drops the search to make again of source on indexer, on every
// indexer for "".
func (r *Reports) Forget(source, indexer string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data.Retries = slices.DeleteFunc(r.data.Retries, func(x Retry) bool {
		return strings.EqualFold(x.Source, source) && (indexer == "" || x.IndexerID == indexer)
	})
}

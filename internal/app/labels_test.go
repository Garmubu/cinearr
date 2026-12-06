package app

import (
	"context"
	"testing"

	"cinearr/internal/indexer"
	"cinearr/internal/model"
)

// The label of the indexer names it, private trackers apart, without the
// commas a label cannot hold.
func TestIndexerTag(t *testing.T) {
	for _, tc := range []struct {
		name    string
		private bool
		want    string
	}{
		{"YTS", false, "indexer:YTS"},
		{"Ultra", true, "private-indexer:Ultra"},
		{"Torrent, Films,  HD", false, "indexer:Torrent Films HD"},
		{" , ", false, ""},
		{"", true, ""},
	} {
		if got := indexerTag(tc.name, tc.private); got != tc.want {
			t.Errorf("indexerTag(%q, %v) = %q, want %q", tc.name, tc.private, got, tc.want)
		}
	}
}

// A release is from a private tracker as the search marked it, or as its
// indexer is set now (a Torznab feed marked private).
func TestReleasePrivate(t *testing.T) {
	a := testApp(t)
	set := a.Store.Settings()
	set.Indexers = []indexer.Config{{ID: "pub", Name: "Public", Kind: "torznab"}, {ID: "priv", Name: "Private", Kind: "torznab", Private: true}}
	if err := a.Store.SaveSettings(set); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, tc := range []struct {
		rel  model.Release
		want bool
	}{
		{model.Release{IndexerID: "pub"}, false},
		{model.Release{IndexerID: "pub", Private: true}, true},
		{model.Release{IndexerID: "priv"}, true},
		{model.Release{IndexerID: "gone"}, false},
	} {
		if got := a.releasePrivate(ctx, tc.rel); got != tc.want {
			t.Errorf("%+v: private = %v", tc.rel, got)
		}
	}
}

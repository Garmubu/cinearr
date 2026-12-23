package indexer

import (
	"strings"
	"testing"
)

// The error of a Torznab site is the whole answer, or an element of the
// feed: it is never read as a search without result.
func TestTorznabError(t *testing.T) {
	x := NewTorznab("x", "Site", "http://127.0.0.1:1/api", "")
	for _, answer := range []string{
		`<?xml version="1.0" encoding="UTF-8"?><error code="100" description="Incorrect user credentials"/>`,
		`<?xml version="1.0"?><rss><error code="100" description="Incorrect user credentials"/></rss>`,
	} {
		rels, err := x.parse([]byte(answer))
		if err == nil || !strings.Contains(err.Error(), "Site: Incorrect user credentials") {
			t.Errorf("%s: %v, %v", answer, rels, err)
		}
	}
	rels, err := x.parse([]byte(`<rss><channel><description>x</description><item><title>Film</title><link>http://a/b</link><size>5</size></item></channel></rss>`))
	if err != nil || len(rels) != 1 || rels[0].Size != 5 {
		t.Errorf("feed: %v, %v", rels, err)
	}
}

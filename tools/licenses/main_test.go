package main

import (
	"os"
	"strings"
	"testing"
)

// The licence of each module compiled into Cinearr goes with the published files,
// and CREDITS.md names it.
func TestLicenses(t *testing.T) {
	list, err := works(all)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := write(&b, all); err != nil {
		t.Fatal(err)
	}
	text := b.String()
	credits, err := os.ReadFile("../../CREDITS.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if !strings.Contains(text, "\n"+x.name+" "+x.version+": ") {
			t.Errorf("no licence of %s", x.name)
		}
		if !strings.Contains(string(credits), "`"+x.name+"`") {
			t.Errorf("%s is not in CREDITS.md", x.name)
		}
	}
	if !strings.Contains(text, "Copyright 2009 The Go Authors") {
		t.Error("no licence of Go")
	}
}

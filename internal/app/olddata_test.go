package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cinearr/internal/bt"
	"cinearr/internal/crossseed"
	"cinearr/internal/decision"
	"cinearr/internal/store"
)

// lost lists what the value old holds and the value got does not: got may
// have more fields, never fewer nor other values.
func lost(path string, old, got any) []string {
	switch o := old.(type) {
	case map[string]any:
		g, _ := got.(map[string]any)
		var out []string
		for k, v := range o {
			if w, ok := g[k]; ok || !empty(v) {
				out = append(out, lost(path+"."+k, v, w)...)
			}
		}
		return out
	case []any:
		g, _ := got.([]any)
		if len(g) != len(o) {
			return []string{fmt.Sprintf("%s: %d items, %d before", path, len(g), len(o))}
		}
		var out []string
		for i := range o {
			out = append(out, lost(fmt.Sprintf("%s[%d]", path, i), o[i], g[i])...)
		}
		return out
	}
	if old != got && !(empty(old) && empty(got)) {
		return []string{fmt.Sprintf("%s: %v, %v before", path, got, old)}
	}
	return nil
}

func empty(v any) bool {
	switch x := v.(type) {
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return v == nil || v == "" || v == false || v == 0.0
}

func decoded(t *testing.T, v any) any {
	t.Helper()
	b, ok := v.([]byte)
	if !ok {
		var err error
		if b, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The data folders of testdata were written by the versions 0.8.0 (the
// latest stable version), 0.9.0_2 and 0.9.0_5: this version opens them, and
// writes them again, without losing anything.
func TestOldData(t *testing.T) {
	const hash = "A7518166A49033D822E231AFF55F43F512E17771"
	for _, version := range []string{"0.8.0", "0.9.0_2", "0.9.0_5"} {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "data-"+version))); err != nil {
				t.Fatal(err)
			}
			raw := func(name string) any {
				b, err := os.ReadFile(filepath.Join("testdata", "data-"+version, name))
				if err != nil {
					t.Fatal(err)
				}
				// the only setting that is meant to change
				term := func(s string) []byte { return []byte(strings.ReplaceAll(s, `\`, `\\`)) }
				return decoded(t, bytes.ReplaceAll(b, term(decision.OldHDRTerm), term(decision.HDRTerm)))
			}
			check := func(name string, got any) {
				t.Helper()
				for _, l := range lost(name, raw(name), decoded(t, got)) {
					t.Error(l)
				}
			}
			st, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if r := st.Recovered(); len(r) != 0 {
				t.Fatalf("files read as damaged: %+v", r)
			}
			check("settings.json", st.Settings())
			if st.Settings().IncludeAdult {
				t.Error("the adult content is shown after an update")
			}
			check("library.json", st.Movies())
			check("series.json", st.AllSeries())
			history := st.History() // the most recent first
			slices.Reverse(history)
			check("history.json", history)
			check("blocklist.json", st.Blocklist())
			// written again
			if err := st.SaveSettings(st.Settings()); err != nil {
				t.Fatal(err)
			}
			_ = st.PutMovie(st.Movies()[0])
			_ = st.PutSeries(st.AllSeries()[0])
			for _, name := range []string{"settings.json", "library.json", "series.json"} {
				b, _ := os.ReadFile(filepath.Join(dir, name))
				check(name, b)
			}

			a := New(st, log.New(io.Discard, "", 0))
			if rows := a.Downloads().Torrents; len(rows) != 1 || rows[0].Title != "Twin Peaks · S02E01" {
				t.Errorf("downloads %+v", rows)
			}

			e := bt.NewSession(filepath.Join(dir, "torrents"), func(string, ...any) {})
			defer e.Close()
			e.Configure(bt.Config{Port: freePort()})
			if err := e.Start(); err != nil {
				t.Fatal(err)
			}
			x, ok := e.Get(hash)
			if !ok || x.Name != "Inception.2010.1080p.BluRay.x264-REAL" || x.Size != 64<<20+30 || len(x.Labels) != 1 || x.Downloaded == 0 {
				t.Errorf("torrent of the integrated client: %+v", x)
			}
			if version == "0.8.0" {
				return // no cross-seed yet
			}
			cs, err := crossseed.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := cs.Save(); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(filepath.Join(dir, crossseed.FileName))
			check(crossseed.FileName, b)
		})
	}
}

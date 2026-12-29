package cardigann

import (
	"reflect"
	"strings"
	"testing"
)

const definition = `---
id: demo
name: Demo Tracker # a comment
description: "Demo: a \"public\" tracker"
language: fr-FR
type: public
encoding: UTF-8
requestDelay: 2.5
followredirect: true
links:
- https://demo.example
legacylinks:
  - https://old.example/
caps:
  categorymappings:
    - {id: 1, cat: Movies, desc: "Films"}
    - {id: 02, cat: Movies/HD, desc: Films "HD"s, default: true}
  modes:
    search: [q]
    movie-search: [q, imdbid]
settings:
  - name: sort
    type: select
    label: Sort
    default: 4
    options:
      4: created
      1: yes
      3: null
      2: 2024-01-02
login:
  path: takelogin.php
  method: post
  selectors: "true"
  inputs:
    username: "{{ .Config.username }}"
    logintype: no
    returnto: /
    keeplogged: 0x1
  error:
    - selector: td.embedded
search:
  paths:
    - path: "{{ if .Keywords }}search/{{ .Keywords }}/1/{{ else }}top/{{ end }}"
      inheritinputs: no
      categories: [1, "2"]
      response:
        type: json
        noResultsMessage: ""
  headers:
    X-Requested-With: XMLHttpRequest
    Accept: ["*/*", text/html]
  allowEmptyInputs: true
  inputs:
    $raw: "&c{{ range .Categories }}={{.}}{{ end }}"
    on: 1.0
    q: ~
  keywordsfilters:
    - name: re_replace
      args: ["\\s+", "+"]
  rows:
    selector: table > tbody > tr:has(a[href^="dl:"])
    after: "1"
  fields:
    title:
      selector: td.name a
      text: ""
    title|append:
      text: 007
    description: # only for some
      case:
        b: Yes
        a: 0.50
        "*": 1
    title:
      optional: true
      selector: a # again
      filters:
        - name: trim
        - name: re_replace
          args: ['(\d)\.(\d)', '$1$2']
        - name: append
          args: " [x]"
        - name: querystring
          args: 12
    date:
      selector: >-
        td.date
        > span
      default: |
        line one

        line two
`

// The order of the keys, those that are repeated and the text of the values are what
// the engine relies on.
func TestParseDefinition(t *testing.T) {
	d, err := ParseDefinition([]byte(definition))
	if err != nil {
		t.Fatal(err)
	}
	empty, seven := "", "007"
	no := false
	want := &Definition{
		ID: "demo", Name: "Demo Tracker", Description: `Demo: a "public" tracker`, Language: "fr-FR", Type: "public", Encoding: "UTF-8",
		RequestDelay: 2.5, Followredirect: true,
		Links: []string{"https://demo.example/"}, Legacylinks: []string{"https://old.example/"},
		Caps: CapabilitiesBlock{
			Categorymappings: []CategoryMapping{{ID: "1", Cat: "Movies", Desc: "Films"}, {ID: "02", Cat: "Movies/HD", Desc: `Films "HD"s`, Default: true}},
			Modes:            map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}},
		},
		Settings: []SettingsField{{Name: "sort", Type: "select", Label: "Sort", Default: "4",
			Options: OrderedStrings{{"4", "created"}, {"1", "yes"}, {"3", ""}, {"2", "2024-01-02"}}}},
		Login: &LoginBlock{
			Path: "takelogin.php", Method: "post", Selectors: true,
			Inputs: OrderedStrings{{"username", "{{ .Config.username }}"}, {"logintype", "no"}, {"returnto", "/"}, {"keeplogged", "0x1"}},
			Error:  []ErrorBlock{{Selector: "td.embedded"}},
		},
		Search: SearchBlock{
			Paths: []SearchPathBlock{{
				Path:          "{{ if .Keywords }}search/{{ .Keywords }}/1/{{ else }}top/{{ end }}",
				Inheritinputs: &no, Categories: []string{"1", "2"}, Response: &ResponseBlock{Type: "json"},
			}},
			Headers:          HeaderMap{"X-Requested-With": {"XMLHttpRequest"}, "Accept": {"*/*", "text/html"}},
			AllowEmptyInputs: true,
			Inputs:           OrderedStrings{{"$raw", "&c{{ range .Categories }}={{.}}{{ end }}"}, {"on", "1.0"}, {"q", ""}},
			Keywordsfilters:  []FilterBlock{{Name: "re_replace", Args: List{`\s+`, "+"}}},
			Rows:             RowsBlock{Selector: `table > tbody > tr:has(a[href^="dl:"])`, After: 1},
			Fields: FieldList{
				{"title", SelectorBlock{Selector: "td.name a", Text: &empty}},
				{"title|append", SelectorBlock{Text: &seven}},
				{"description", SelectorBlock{Case: OrderedStrings{{"b", "Yes"}, {"a", "0.50"}, {"*", "1"}}}},
				{"title", SelectorBlock{Optional: true, Selector: "a", Filters: []FilterBlock{
					{Name: "trim"}, {Name: "re_replace", Args: List{`(\d)\.(\d)`, "$1$2"}}, {Name: "append", Args: List{" [x]"}}, {Name: "querystring", Args: List{"12"}}}}},
				{"date", SelectorBlock{Selector: "td.date > span", Default: "line one\n\nline two\n"}},
			},
		},
	}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("got  %+v\nwant %+v", d, want)
	}
	// written on Windows, with something after it
	again, err := ParseDefinition([]byte("\ufeff" + strings.ReplaceAll(definition, "\n", "\r\n") + "...\r\n---\r\nid: [\r\n"))
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Errorf("with the line ends of Windows: %v\n%+v", err, again)
	}
}

func TestParseDefinitionDefaults(t *testing.T) {
	d, err := ParseDefinition([]byte("id: a\nlinks: [https://a.b/]\nsearch: {path: browse}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Settings) != 2 || d.Encoding != "UTF-8" || len(d.Search.Paths) != 1 || d.Search.Paths[0].Path != "browse" {
		t.Errorf("%+v", d)
	}
	if d, err := ParseDefinition([]byte("id: a\nlinks: [https://a.b/]\nsettings: []\n")); err != nil || len(d.Settings) != 0 {
		t.Errorf("a site that asks for nothing: %+v, %v", d, err)
	}
	for name, text := range map[string]string{
		"nothing":            "",
		"no id":              "links: [https://a.b/]",
		"no address":         "id: a",
		"not a definition":   "<html>",
		"a list":             "- id: a",
		"cut":                "id: a\nlinks: [https://a.b/",
		"a list for a name":  "id: a\nname: [x]\nlinks: [https://a.b/]",
		"fields not a map":   "id: a\nlinks: [https://a.b/]\nsearch: {fields: [title]}",
		"a field not a map":  "id: a\nlinks: [https://a.b/]\nsearch: {fields: {title: a}}",
		"inputs not a map":   "id: a\nlinks: [https://a.b/]\nsearch: {inputs: [a]}",
		"anchor of anchors":  "id: a\nlinks: &l [*l]",
		"far too many ways ": "id: a\nlinks: [https://a.b/]\nsearch: " + strings.Repeat("{a: ", 20_000),
	} {
		if d, err := ParseDefinition([]byte(text)); err == nil {
			t.Errorf("%s: accepted, %+v", name, d)
		}
	}
}

func FuzzDefinition(f *testing.F) {
	f.Add([]byte(definition))
	f.Fuzz(func(_ *testing.T, data []byte) {
		_, _ = ParseDefinition(data)
	})
}

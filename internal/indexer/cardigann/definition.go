// Package cardigann ports Prowlarr's Cardigann engine: it runs the YAML
// indexer definitions published by the Prowlarr project (hundreds of public
// and private torrent sites) without site-specific code.
package cardigann

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// The definitions repeat keys, in search.fields above all.
var repeatedKeys = yaml.WithUniqueKeys(false)

var numberOrBool = regexp.MustCompile(`^(?i:true|false|[0-9.]+)$`)

// unquote lets a number, a true or a false between quotes be read as one, as Prowlarr
// does. A field that is a text takes the value as it is written in any case.
func unquote(n *yaml.Node) {
	if numberOrBool.MatchString(n.Value) {
		n.Tag, n.Style = "", 0
	}
	for _, c := range n.Content {
		unquote(c)
	}
}

// text is a value as it is written: the engine reads the numbers, the dates and the
// yes or no by itself.
func text(n *yaml.Node) string {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.ShortTag() == "!!null" {
		return ""
	}
	return n.Value
}

// List is a list of strings, or a single one.
type List []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (l *List) UnmarshalYAML(n *yaml.Node) error {
	*l = List{}
	if n.Kind != yaml.SequenceNode {
		*l = List{text(n)}
	}
	for _, v := range n.Content {
		*l = append(*l, text(v))
	}
	return nil
}

// KV is an ordered string pair.
type KV struct {
	Key, Value string
}

// OrderedStrings is an ordered map[string]string (inputs, case, options).
type OrderedStrings []KV

// UnmarshalYAML implements yaml.Unmarshaler.
func (o *OrderedStrings) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return errors.New("expected mapping")
	}
	for i := 0; i < len(n.Content); i += 2 {
		*o = append(*o, KV{n.Content[i].Value, text(n.Content[i+1])})
	}
	return nil
}

// Get returns the value for key.
func (o OrderedStrings) Get(key string) (string, bool) {
	for _, kv := range o {
		if kv.Key == key {
			return kv.Value, true
		}
	}
	return "", false
}

// FieldList keeps search.fields in order, duplicates included.
type FieldList []FieldEntry

// FieldEntry is one search field.
type FieldEntry struct {
	Key   string
	Block SelectorBlock
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (f *FieldList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return errors.New("fields: expected mapping")
	}
	for i := 0; i < len(n.Content); i += 2 {
		e := FieldEntry{Key: n.Content[i].Value}
		if err := n.Content[i+1].Load(&e.Block, repeatedKeys); err != nil {
			return fmt.Errorf("field %s: %w", e.Key, err)
		}
		*f = append(*f, e)
	}
	return nil
}

// HeaderMap accepts "name: value" or "name: [value]".
type HeaderMap map[string]List

// Definition mirrors CardigannDefinition.
type Definition struct {
	ID              string
	Settings        []SettingsField
	Name            string
	Description     string
	Type            string
	Language        string
	Encoding        string
	RequestDelay    float64 `yaml:"requestDelay"`
	Links           []string
	Legacylinks     []string
	Followredirect  bool
	TestLinkTorrent *bool
	Caps            CapabilitiesBlock
	Login           *LoginBlock
	Search          SearchBlock
	Download        *DownloadBlock
}

// SettingsField is a user setting declared by the definition.
type SettingsField struct {
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Label    string         `json:"label"`
	Default  string         `json:"default"`
	Defaults []string       `json:"defaults,omitempty"`
	Options  OrderedStrings `json:"options,omitempty"`
}

// CategoryMapping maps a tracker category to a Newznab category.
type CategoryMapping struct {
	ID      string
	Cat     string
	Desc    string
	Default bool
}

// CapabilitiesBlock mirrors CapabilitiesBlock.
type CapabilitiesBlock struct {
	Categories       OrderedStrings
	Categorymappings []CategoryMapping
	Modes            map[string][]string
	Allowrawsearch   bool
}

// CaptchaBlock describes a login captcha (not supported interactively).
type CaptchaBlock struct {
	Type     string
	Selector string
	Input    string
}

// LoginBlock mirrors LoginBlock.
type LoginBlock struct {
	Path              string
	Submitpath        string
	Cookies           []string
	Method            string
	Form              string
	Selectors         bool
	Inputs            OrderedStrings
	Selectorinputs    map[string]SelectorBlock
	Getselectorinputs map[string]SelectorBlock
	Error             []ErrorBlock
	Test              *PageTestBlock
	Captcha           *CaptchaBlock
	Headers           HeaderMap
}

// ErrorBlock mirrors ErrorBlock.
type ErrorBlock struct {
	Path     string
	Selector string
	Message  *SelectorBlock
}

// SelectorBlock mirrors SelectorBlock.
type SelectorBlock struct {
	Selector  string
	Optional  bool
	Default   string
	Text      *string
	Attribute string
	Remove    string
	Filters   []FilterBlock
	Case      OrderedStrings
}

// FilterBlock mirrors FilterBlock; Args is a string or a list.
type FilterBlock struct {
	Name string
	Args List
}

// ArgString returns the first of Args (or "").
func (f FilterBlock) ArgString() string {
	if len(f.Args) > 0 {
		return f.Args[0]
	}
	return ""
}

// PageTestBlock mirrors PageTestBlock.
type PageTestBlock struct {
	Path     string
	Selector string
}

// SearchBlock mirrors SearchBlock.
type SearchBlock struct {
	Path                 string
	Paths                []SearchPathBlock
	Headers              HeaderMap
	Keywordsfilters      []FilterBlock
	AllowEmptyInputs     bool `yaml:"allowEmptyInputs"`
	Inputs               OrderedStrings
	Error                []ErrorBlock
	Preprocessingfilters []FilterBlock
	Rows                 RowsBlock
	Fields               FieldList
}

// RowsBlock mirrors RowsBlock.
type RowsBlock struct {
	Selector                        string
	Optional                        bool
	Attribute                       string
	Remove                          string
	Filters                         []FilterBlock
	After                           int
	Dateheaders                     *SelectorBlock
	Count                           *SelectorBlock
	Multiple                        bool
	MissingAttributeEqualsNoResults bool `yaml:"missingAttributeEqualsNoResults"`
}

// SearchPathBlock mirrors SearchPathBlock.
type SearchPathBlock struct {
	Path           string
	Method         string
	Inputs         OrderedStrings
	Queryseparator string
	Categories     []string
	Inheritinputs  *bool
	Followredirect bool
	Response       *ResponseBlock
}

// ResponseBlock mirrors ResponseBlock.
type ResponseBlock struct {
	Type             string
	NoResultsMessage string `yaml:"noResultsMessage"`
}

// RequestBlock mirrors RequestBlock.
type RequestBlock struct {
	Path           string
	Method         string
	Inputs         OrderedStrings
	Queryseparator string
}

// SelectorField mirrors SelectorField.
type SelectorField struct {
	Selector          string
	Attribute         string
	Usebeforeresponse bool
	Filters           []FilterBlock
}

// BeforeBlock mirrors BeforeBlock.
type BeforeBlock struct {
	Path         string
	Method       string
	Inputs       OrderedStrings
	Pathselector *SelectorField
}

// InfohashBlock mirrors InfohashBlock.
type InfohashBlock struct {
	Hash              *SelectorField
	Title             *SelectorField
	Usebeforeresponse bool
}

// DownloadBlock mirrors DownloadBlock.
type DownloadBlock struct {
	Selectors []SelectorField
	Method    string
	Before    *BeforeBlock
	Infohash  *InfohashBlock
	Headers   HeaderMap
}

// ParseDefinition decodes a YAML definition and applies Prowlarr's cleanup
// (default credentials settings, default encoding, single path).
func ParseDefinition(data []byte) (*Definition, error) {
	var (
		page yaml.Node
		d    Definition
	)
	if err := yaml.Load(data, &page, yaml.WithSingleDocument()); err != nil {
		return nil, err
	}
	unquote(&page)
	if err := page.Load(&d, repeatedKeys); err != nil {
		return nil, err
	}
	if d.ID == "" {
		return nil, fmt.Errorf("definition has no id")
	}
	if len(d.Links) == 0 {
		return nil, fmt.Errorf("definition %s has no links", d.ID)
	}
	if d.Settings == nil {
		d.Settings = []SettingsField{
			{Name: "username", Label: "Username", Type: "text"},
			{Name: "password", Label: "Password", Type: "password"},
		}
	}
	if d.Encoding == "" {
		d.Encoding = "UTF-8"
	}
	if d.Search.Path != "" && len(d.Search.Paths) == 0 {
		d.Search.Paths = []SearchPathBlock{{Path: d.Search.Path}}
	}
	for i, l := range d.Links {
		if !strings.HasSuffix(l, "/") {
			d.Links[i] = l + "/"
		}
	}
	return &d, nil
}

// SupportsImdbMovieSearch reports whether movie-search accepts imdbid.
func (d *Definition) SupportsImdbMovieSearch() bool {
	for _, m := range d.Caps.Modes["movie-search"] {
		if m == "imdbid" {
			return true
		}
	}
	return false
}

// SupportsTVSearch reports whether the site has a series search mode and
// which ids it accepts (imdbid, tvdbid, tmdbid).
func (d *Definition) SupportsTVSearch(param string) bool {
	for _, m := range d.Caps.Modes["tv-search"] {
		if m == param {
			return true
		}
	}
	return false
}

// UnmarshalJSON keeps the key order of a JSON object.
func (o *OrderedStrings) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		if tok == nil {
			return nil
		}
		return fmt.Errorf("expected object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		var v any
		if err := dec.Decode(&v); err != nil {
			return err
		}
		s, _ := v.(string)
		if s == "" && v != nil {
			s = fmt.Sprint(v)
		}
		*o = append(*o, KV{fmt.Sprint(kt), s})
	}
	return nil
}

// MarshalJSON writes the pairs as an object (order preserved).
func (o OrderedStrings) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv.Key)
		v, _ := json.Marshal(kv.Value)
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

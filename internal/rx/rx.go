// Package rx runs the regular expressions of Radarr, Sonarr and Prowlarr, and those
// of the indexer definitions. They are kept as they were written, for .NET, whose
// engine github.com/dlclark/regexp2 is a port of.
//
// It adds to regexp2 what they all need: a search has a limited time, after which
// it finds nothing. A slow expression, that of a definition for instance, or the
// text of a site cannot block Cinearr.
package rx

import (
	"strconv"
	"sync"
	"time"

	"github.com/dlclark/regexp2/v2"
)

// maxTime is the longest time of a search.
const maxTime = time.Second

// Options are those of .NET.
type Options = regexp2.RegexOptions

// The options used.
const (
	IgnoreCase              = regexp2.IgnoreCase
	Multiline               = regexp2.Multiline
	Singleline              = regexp2.Singleline
	IgnorePatternWhitespace = regexp2.IgnorePatternWhitespace
	ExplicitCapture         = regexp2.ExplicitCapture
)

// Match is a match and its groups, whose positions are counted in characters.
type Match = regexp2.Match

// Regexp is a compiled expression. It is safe for concurrent use.
type Regexp struct{ re *regexp2.Regexp }

// Compile reads an expression.
func Compile(pattern string, opts Options) (*Regexp, error) {
	re, err := regexp2.Compile(pattern, opts)
	if err != nil {
		return nil, err
	}
	re.MatchTimeout = maxTime
	return &Regexp{re}, nil
}

// MustCompile is Compile for an expression of Cinearr.
func MustCompile(pattern string, opts Options) *Regexp {
	re, err := Compile(pattern, opts)
	if err != nil {
		panic(err)
	}
	return re
}

var cache sync.Map // cacheKey -> *Regexp

type cacheKey struct {
	pattern string
	opts    Options
}

// Cached is Compile for the expression of a definition, read once.
func Cached(pattern string, opts Options) (*Regexp, error) {
	k := cacheKey{pattern, opts}
	if v, ok := cache.Load(k); ok {
		return v.(*Regexp), nil
	}
	re, err := Compile(pattern, opts)
	if err == nil {
		cache.Store(k, re)
	}
	return re, err
}

func (r *Regexp) String() string { return r.re.String() }

// MatchString reports whether s has a match.
func (r *Regexp) MatchString(s string) bool {
	ok, err := r.re.MatchString(s)
	return ok && err == nil
}

// FindStringMatch returns the first match, or nil.
func (r *Regexp) FindStringMatch(s string) *Match {
	m, err := r.re.FindStringMatch(s)
	if err != nil {
		return nil
	}
	return m
}

// FindAllStringMatch returns every match.
func (r *Regexp) FindAllStringMatch(s string) (all []*Match) {
	m, err := r.re.FindStringMatch(s)
	for ; m != nil && err == nil; m, err = r.re.FindNextMatch(m) {
		all = append(all, m)
	}
	return all
}

// LastMatch returns the last match, or nil.
func (r *Regexp) LastMatch(s string) *Match {
	if all := r.FindAllStringMatch(s); len(all) > 0 {
		return all[len(all)-1]
	}
	return nil
}

// ReplaceAllString replaces every match by repl, written as in .NET ($1, ${name}).
func (r *Regexp) ReplaceAllString(s, repl string) string {
	out, err := r.re.Replace(s, repl, -1, -1)
	if err != nil {
		return s
	}
	return out
}

// ReplaceAllStringFunc replaces every match by the result of f.
func (r *Regexp) ReplaceAllStringFunc(s string, f func(*Match) string) string {
	out, err := r.re.ReplaceFunc(s, func(m Match) string { return f(&m) }, -1, -1)
	if err != nil {
		return s
	}
	return out
}

// Split cuts s around the matches.
func (r *Regexp) Split(s string) []string {
	parts, err := r.re.Split(s, -1)
	if err != nil {
		return []string{s}
	}
	return parts
}

// Has reports whether a group of m, given by its name or its number, took part in
// the match.
func Has(m *Match, group string) bool {
	g := groupOf(m, group)
	return g != nil && len(g.Captures) > 0
}

// Text is the text of a group of m. As in .NET, it is empty when the group took no
// part in the match, or when the expression has no such group.
func Text(m *Match, group string) string {
	if g := groupOf(m, group); g != nil {
		return g.String()
	}
	return ""
}

func groupOf(m *Match, group string) *regexp2.Group {
	if n, err := strconv.Atoi(group); err == nil {
		return m.GroupByNumber(n)
	}
	return m.GroupByName(group)
}

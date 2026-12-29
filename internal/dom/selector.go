package dom

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

// The definitions have a few things that cascadia does not: :contains("Text") looks at
// the case of the text, :has may begin with a combinator, as in :has(~ div), and a
// value without quotes may be a number, as in [border=1].

// Selector is a list of CSS selectors.
type Selector struct {
	list cascadia.SelectorGroup
	// has are the :has(> x), :has(+ x) and :has(~ x): in list, the attribute
	// cinearr-has0 stands for the first one, and is given to the elements it is true
	// of during a search. The element that x starts from has the attribute cinearr-has.
	has []cascadia.SelectorGroup
}

const mark = "cinearr-has"

var relativeHas = regexp.MustCompile(`(?i):has\(\s*[>+~]`)

// Compile reads a list of selectors.
func Compile(selector string) (*Selector, error) {
	s := &Selector{}
	text := forCascadia(selector)
	parse := func(text string) (cascadia.SelectorGroup, error) {
		list, err := cascadia.ParseGroup(strings.TrimSpace(text))
		if err != nil {
			return nil, fmt.Errorf("selector %q: %w", selector, err)
		}
		return list, nil
	}
	for { // the last one first: another one may hold it
		all := relativeHas.FindAllStringIndex(text, -1)
		if len(all) == 0 {
			break
		}
		start := all[len(all)-1][0]
		inside := start + len(":has(")
		from, end := "", inside
		for {
			begin := end
			end = next(text, begin)
			from += "[" + mark + "] " + text[begin:end]
			if end == len(text) || text[end] == ')' {
				break
			}
			from += ","
			end++
		}
		if end == len(text) {
			break // cascadia tells what is wrong
		}
		has, err := parse(from)
		if err != nil {
			return nil, err
		}
		text = text[:start] + "[" + mark + strconv.Itoa(len(s.has)) + "]" + text[end+1:]
		s.has = append(s.has, has)
	}
	list, err := parse(text)
	s.list = list
	return s, err
}

// next is the place of the comma or of the parenthesis that ends the selector that
// starts at i, or the length of the text.
func next(text string, i int) int {
	quote, depth := byte(0), 0
	for ; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case c == ')' || c == ',' && depth == 0:
			return i
		}
	}
	return len(text)
}

// marked calls search while the elements of the page of n that has is true of have
// their attribute.
func (s *Selector) marked(n *Node, search func()) {
	if len(s.has) > 0 {
		root := n
		for root.Parent != nil {
			root = root.Parent
		}
		for i, has := range s.has {
			for e := range root.Descendants() {
				if e.Type != html.ElementNode {
					continue
				}
				own := e.Attr
				e.Attr = append(own[:len(own):len(own)], html.Attribute{Key: mark})
				found := cascadia.Query(e.Parent, has) != nil
				e.Attr = own
				if found {
					e.Attr = append(own[:len(own):len(own)], html.Attribute{Key: mark + strconv.Itoa(i)})
					defer func() { e.Attr = own }()
				}
			}
		}
	}
	search()
}

// Match reports whether the element n is one of those of the selector.
func (s *Selector) Match(n *Node) (ok bool) {
	s.marked(n, func() { ok = s.list.Match(n) })
	return ok
}

// Query returns the first element of n that the selector finds, or nil.
func (s *Selector) Query(n *Node) (first *Node) {
	s.marked(n, func() { first = cascadia.Query(n, s.list) })
	return first
}

// QueryAll returns the elements of n that the selector finds.
func (s *Selector) QueryAll(n *Node) (all []*Node) {
	s.marked(n, func() { all = cascadia.QueryAll(n, s.list) })
	return all
}

// QuerySelector is Query for a selector used once.
func QuerySelector(n *Node, selector string) (*Node, error) {
	s, err := Compile(selector)
	if err != nil {
		return nil, err
	}
	return s.Query(n), nil
}

// QuerySelectorAll is QueryAll for a selector used once.
func QuerySelectorAll(n *Node, selector string) ([]*Node, error) {
	s, err := Compile(selector)
	if err != nil {
		return nil, err
	}
	return s.QueryAll(n), nil
}

// Matches is Match for a selector used once.
func Matches(n *Node, selector string) (bool, error) {
	s, err := Compile(selector)
	return err == nil && s.Match(n), err
}

var (
	// the beginning of :contains(text) and of :containsOwn(text)
	contains = regexp.MustCompile(`^(?i):contains(own)?\(\s*`)
	// [name=value], without quotes or empty
	bareValue = regexp.MustCompile(`^\[\s*([\w-]+)\s*([*^$~|!]?=)\s*(?:""|\'\'|([^\s"'\]]+))\s*\]`)
)

// forCascadia writes a selector as cascadia reads it. :contains("Text") becomes
// :matches(Text), a regular expression whose case counts; :not(:hover) is true of
// every element, and leaves out the texts, which cascadia would find too.
func forCascadia(selector string) string {
	var out strings.Builder
	quote := byte(0)
	for i := 0; i < len(selector); i++ {
		c := selector[i]
		switch {
		case c == '\\' && i+1 < len(selector):
			out.WriteByte(c)
			i++
			c = selector[i]
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ':':
			m := contains.FindStringSubmatch(selector[i:])
			if m == nil {
				break
			}
			text, end := argument(selector, i+len(m[0]))
			if end < 0 {
				return selector // cascadia tells what is wrong
			}
			fmt.Fprintf(&out, ":matches%s(%s):not(:hover", m[1], quoted(text))
			i, c = end, ')'
		case c == '[':
			m := bareValue.FindStringSubmatch(selector[i:])
			if m == nil {
				break
			}
			if m[3] == "" && slices.Contains([]string{"^=", "$=", "*="}, m[2]) {
				out.WriteString(":hover") // nothing begins with an empty text, as in a browser
			} else {
				fmt.Fprintf(&out, `[%s%s"%s"]`, m[1], m[2], m[3])
			}
			i += len(m[0]) - 1
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// argument reads the text of a pseudo-class that starts at i, a string or not, and
// returns where its parenthesis is closed (-1: it is not).
func argument(s string, i int) (text string, end int) {
	var b strings.Builder
	quote, depth := byte(0), 0
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		quote = s[i]
		i++
	}
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			char, size := escaped(s[i+1:])
			b.WriteString(char)
			i += size
			continue
		case quote != 0 && c == quote:
			for i++; i < len(s) && s[i] == ' '; i++ {
			}
			if i < len(s) && s[i] == ')' {
				return b.String(), i
			}
			return "", -1
		case quote == 0 && c == '(':
			depth++
		case quote == 0 && c == ')':
			if depth--; depth < 0 {
				return strings.Trim(b.String(), " \t\r\n"), i // not a no-break space
			}
		}
		b.WriteByte(s[i])
	}
	return "", -1
}

// escaped reads what follows a backslash: a character given by its number (\00a0),
// which a space may end, or itself.
func escaped(s string) (char string, size int) {
	for size < 6 && size < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[size]) >= 0 {
		size++
	}
	if size == 0 {
		_, size = utf8.DecodeRuneInString(s)
		return s[:size], size
	}
	n, _ := strconv.ParseUint(s[:size], 16, 32)
	if size < len(s) && s[size] == ' ' {
		size++
	}
	return string(rune(n)), size
}

// quoted is a regular expression that matches the text, without the parentheses and
// the brackets by which cascadia finds its end.
func quoted(text string) string {
	var b strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, `\x{%x}`, r)
		}
	}
	return b.String()
}

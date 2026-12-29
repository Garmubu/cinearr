// Package dom reads the pages of the sites and finds elements in them with CSS
// selectors: golang.org/x/net/html corrects a page as a browser does, and cascadia
// runs the selectors. The indexer definitions were written for AngleSharp: the
// package adds what they expect besides, which is in selector.go, and the answers in
// XML.
package dom

import (
	"encoding/xml"
	"io"
	"strings"

	"golang.org/x/net/html"
)

// Node is an element, a text or the document itself.
type Node = html.Node

// Parse reads a page. One that cannot be read is an empty document.
func Parse(page string) *Node {
	// what is in <noscript> is part of the page: no script runs here
	doc, err := html.ParseWithOptions(strings.NewReader(page), html.ParseOptionEnableScripting(false))
	if err != nil {
		return &Node{Type: html.DocumentNode}
	}
	return doc
}

// maxDepth is how many elements of an answer in XML may be inside one another, as in
// a page: the functions that go through them call themselves.
const maxDepth = 512

// ParseXML reads an answer in XML, whose names are taken in lower case, as those of
// the selectors are. What follows an error is left out.
func ParseXML(page string) *Node {
	doc := &Node{Type: html.DocumentNode}
	d := xml.NewDecoder(strings.NewReader(page))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // already in UTF-8
	name := func(n xml.Name) string {
		if n.Space != "" {
			return strings.ToLower(n.Space + ":" + n.Local)
		}
		return strings.ToLower(n.Local)
	}
	at, depth := doc, 0
	for {
		t, err := d.RawToken()
		if err != nil || depth > maxDepth {
			return doc
		}
		switch t := t.(type) {
		case xml.StartElement:
			n := &Node{Type: html.ElementNode, Data: name(t.Name)}
			for _, a := range t.Attr {
				n.Attr = append(n.Attr, html.Attribute{Key: name(a.Name), Val: a.Value})
			}
			at.AppendChild(n)
			at, depth = n, depth+1
		case xml.EndElement:
			for n, above := at, depth-1; n != doc; n, above = n.Parent, above-1 {
				if n.Data == name(t.Name) {
					at, depth = n.Parent, above
					break
				}
			}
		case xml.CharData:
			at.AppendChild(&Node{Type: html.TextNode, Data: string(t)})
		}
	}
}

// Attr is an attribute of n, and whether it has it.
func Attr(n *Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val, true
		}
	}
	return "", false
}

// Text is the text of n and of all that it holds.
func Text(n *Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}

// Parent is the element that holds n, or nil.
func Parent(n *Node) *Node {
	if p := n.Parent; p != nil && p.Type == html.ElementNode {
		return p
	}
	return nil
}

// Previous is the element before n in the same one, or nil.
func Previous(n *Node) *Node {
	for n = n.PrevSibling; n != nil && n.Type != html.ElementNode; n = n.PrevSibling {
	}
	return n
}

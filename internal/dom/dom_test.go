package dom

import (
	"strings"
	"testing"
)

const page = `<!DOCTYPE html><html><head><title>T &amp; co</title>
<script>var x = "<td>not a cell</td>";</script></head>
<body><div id="main" class="box wide">
<table class="table-list">
<tr><th>Name</th><th>Size</th></tr>
<tr class="row"><td class="name"><a href="/cat">Movies</a><a href="/torrent/1/Movie.2020.1080p">Movie.2020.1080p.WEB-DL</a></td><td class="size">1.4 GB<span>x</span></td><td>12</td>
<tr class="row new"><td class="name"><a href="/cat">Movies</a><a href="/torrent/2/Other">Other.2019.720p</a></td><td class="size">700&nbsp;MB</td><td>3</td>
</table>
<ul><li>a<li>b<li data-x="1">c</ul>
<p>one<p>two
<a class="magnet" href="magnet:?xt=urn:btih:ABC">Magnet</a>
</div></body></html>`

func TestParseAndSelect(t *testing.T) {
	doc := Parse(page)
	q := func(selector string) []*Node {
		t.Helper()
		n, err := QuerySelectorAll(doc, selector)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for selector, want := range map[string]int{
		"table.table-list > tbody > tr":     3, // a browser adds <tbody>
		"tr.row":                            2,
		`tr:has(td:contains("700\00a0MB"))`: 1,
		"tr.row:not(.new)":                  1,
		"li":                                3, // <li> closed by the next one
		`li[data-x="1"]`:                    1,
		`a[href^="magnet:"]`:                1,
		"p":                                 2,
		"td":                                6, // none in the script
		"tr > td:last-child":                2,
		"div#main.box.wide > table tr:nth-child(odd)":   2,
		"tr:has(> td.size)":                             2,
		"div:has(> td.size)":                            0,
		"tr:has(> td.size > span)":                      1,
		"tr:has(+ tr.new)":                              1,
		"tr:has(~ tr a[href^='/torrent/'])":             2,
		`tr:HAS( ~ tr.new):not(.new)`:                   2,
		"tr:has(> th, + tr.new)":                        2,
		"table:has(> tbody:has(> tr.new))":              1,
		"tr:has(> td.size):has(> td span) td.name":      1,
		"li[data-x=1]":                                  1,
		`li[ data-x = '1' ], li[data-x!=2]:contains(b)`: 2,
		`a[href*=""], a[href^=''], a[href$=""]`:         0, // as in a browser
		`a[title=""]`:                                   0,
		"th + th":                                       1,
		"a.magnet, th":                                  3,
		"\n\ttr.row ,\n\tli ":                           5,
		`td:contains("1.4 GB")`:                         1,
		`td:contains("1.4 gb")`:                         0, // the case counts
		`td:contains('GB')`:                             1,
		`td:contains(GB)`:                               1,
		`td:containsOwn("x")`:                           0,
		`span:containsOwn("x")`:                         1,
		`td.size:contains(\00a0x)`:                      0,
		`:contains("(no) [such] \\ text")`:              0,
		`a[href="/cat"]:contains("Movies"):not([title=":contains("])`: 2,
	} {
		if n := q(selector); len(n) != want {
			t.Errorf("%s: %d elements, want %d", selector, len(n), want)
		}
	}
	rows := q("tr.row")
	a, _ := QuerySelector(rows[0], "td.name a:nth-child(2)")
	if href, ok := Attr(a, "HREF"); !ok || href != "/torrent/1/Movie.2020.1080p" {
		t.Errorf("href %q", href)
	}
	if _, ok := Attr(a, "title"); ok {
		t.Error("an attribute it does not have")
	}
	if n := q("title"); Text(n[0]) != "T & co" {
		t.Errorf("title %q", Text(n[0]))
	}
	if ok, err := Matches(rows[1], "tr.new"); !ok || err != nil {
		t.Errorf("%v %v", ok, err)
	}
	if n, err := QuerySelector(doc, "video"); n != nil || err != nil {
		t.Errorf("%v %v", n, err)
	}
	if Previous(rows[1]) != rows[0] || Previous(q("th")[0]) != nil || Parent(rows[0]) != q("tbody")[0] || Parent(q("html")[0]) != nil {
		t.Error("the elements around")
	}
	size, _ := QuerySelector(rows[0], "td.size")
	size.RemoveChild(q("td.size > span")[0])
	if Text(size) != "1.4 GB" || Text(size.FirstChild) != "1.4 GB" {
		t.Errorf("size %q", Text(size))
	}
	if _, ok := Attr(rows[0], mark+"0"); ok || len(rows[0].Attr) != 1 {
		t.Errorf("attributes left on the page: %v", rows[0].Attr)
	}
	for _, wrong := range []string{"tr:has(> td", "tr:has(> )", "td:contains(", `td:contains("x"`, "td:contains('x' y)", "td:unknown", "td[", ""} {
		if _, err := QuerySelector(doc, wrong); err == nil {
			t.Errorf("%q accepted", wrong)
		}
	}
}

// What is in <noscript> is part of the page, as for the engine that the definitions
// were written for.
func TestNoscript(t *testing.T) {
	if n, _ := QuerySelector(Parse(`<noscript><a href="/x">x</a></noscript>`), `a[href="/x"]`); n == nil {
		t.Error("not found")
	}
}

// A page or an answer made to be too deep is cut.
func TestDeepPage(t *testing.T) {
	for _, doc := range []*Node{Parse(strings.Repeat("<div>", 100_000)), ParseXML(strings.Repeat("<div>", 100_000))} {
		if n, err := QuerySelectorAll(doc, "div"); err != nil || len(n) > 1000 {
			t.Errorf("%d elements, %v", len(n), err)
		}
	}
	doc := ParseXML(strings.Repeat("<a><b><c></a>", 1000))
	if n, err := QuerySelectorAll(doc, "a"); err != nil || len(n) != 1000 {
		t.Errorf("%d elements, %v", len(n), err)
	}
}

func TestParseXML(t *testing.T) {
	doc := ParseXML(`<?xml version="1.0" encoding="windows-1251"?>
<rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><title>Site</title>
<item><title>Film &amp; Co &eacute;</title><Link>http://a.b/1</Link><enclosure url="http://a.b/1.torrent" Length="12"/>
<torznab:attr name="seeders" value="5"/><description><![CDATA[<b>1.5 GB</b> Начало]]></description></item>
<item><title>Other</title><br></item>
</channel></rss> <unclosed>`)
	items, err := QuerySelectorAll(doc, "rss > channel > item")
	if err != nil || len(items) != 2 {
		t.Fatalf("%d items, %v", len(items), err)
	}
	text := func(selector string) string {
		n, err := QuerySelector(items[0], selector)
		if n == nil {
			t.Fatalf("%s: nothing, %v", selector, err)
		}
		return Text(n)
	}
	if got := text("title"); got != "Film & Co é" {
		t.Errorf("title %q", got)
	}
	if got := text("link"); got != "http://a.b/1" {
		t.Errorf("link %q", got)
	}
	if got := text("description"); got != "<b>1.5 GB</b> Начало" {
		t.Errorf("description %q", got)
	}
	n, _ := QuerySelector(items[0], "enclosure[url]")
	if size, _ := Attr(n, "length"); size != "12" {
		t.Errorf("length %q", size)
	}
	n, err = QuerySelector(items[0], `torznab\:attr[name="seeders"]`)
	if n == nil {
		t.Fatalf("no torznab:attr, %v", err)
	}
	if v, _ := Attr(n, "value"); v != "5" {
		t.Errorf("seeders %q", v)
	}
	if Text(ParseXML("not XML")) != "not XML" || Text(ParseXML("<a>x</b></a>y")) != "xy" {
		t.Error("an answer that is not XML")
	}
}

func FuzzPage(f *testing.F) {
	f.Add(page, "td:has(> a[href*=x]:contains('y')), li:nth-child(2n+1) ~ *")
	f.Fuzz(func(_ *testing.T, text, selector string) {
		s, err := Compile(selector)
		if err != nil {
			return
		}
		for _, doc := range []*Node{Parse(text), ParseXML(text)} {
			for _, n := range s.QueryAll(doc) {
				Text(n)
			}
		}
	})
}

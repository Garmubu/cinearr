package subtitles

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A television reads fewer formats of subtitles than a player: the SubRip and SubStation
// files are written again in SubRip (DLNA) or WebVTT (Chromecast), their text alone.

// ErrConvert is returned for a subtitle that cannot be converted.
var ErrConvert = errors.New("this subtitle cannot be converted")

// line is a text shown from start to end. Its only tags are <i>, <b> and <u>.
type line struct {
	start, end time.Duration
	text       string
}

// Convert writes a subtitle (UTF-8, whose format is the extension from) in the format of
// the extension to, ".srt" or ".vtt". Its lines are shown later by delay.
func Convert(data []byte, from, to string, delay time.Duration) ([]byte, error) {
	text := strings.ReplaceAll(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var lines []line
	switch from {
	case ".srt", ".vtt":
		lines = readTimed(text, from == ".vtt")
	case ".ass", ".ssa":
		lines = readStation(text)
	}
	for i := range lines {
		lines[i].start, lines[i].end = max(0, lines[i].start+delay), lines[i].end+delay
	}
	lines = slices.DeleteFunc(lines, func(l line) bool { return l.end <= l.start || l.text == "" })
	if len(lines) == 0 {
		return nil, ErrConvert
	}
	slices.SortStableFunc(lines, func(a, b line) int { return int(a.start - b.start) })
	var b strings.Builder
	if to == ".vtt" {
		b.WriteString("WEBVTT\n\n")
		for _, l := range lines {
			fmt.Fprintf(&b, "%s --> %s\n%s\n\n", clock(l.start, "."), clock(l.end, "."), escapeVTT(l.text))
		}
		return []byte(b.String()), nil
	}
	b.WriteString("\uFEFF") // without it, some televisions take the accents for those of another encoding
	for i, l := range lines {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, clock(l.start, ","), clock(l.end, ","), l.text)
	}
	return []byte(strings.ReplaceAll(b.String(), "\n", "\r\n")), nil
}

func clock(d time.Duration, point string) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, point, ms%1000)
}

var (
	timing = regexp.MustCompile(`^\s*(?:(\d+):)?(\d{1,2}):(\d{1,2})[,.](\d{1,3})\s*-->\s*(?:(\d+):)?(\d{1,2}):(\d{1,2})[,.](\d{1,3})`)
	// what is written in braces or in the other tags is a style: {\an8}, <font …>
	style = regexp.MustCompile(`(?i)\{[^{}]*\}|</?(?:font|span|c|v|lang|ruby|rt)\b[^<>]*>|<\d[\d:.]*>`)
	kept  = regexp.MustCompile(`(?i)</?[ibu]>`)
	// a drawing, not a text
	drawing = regexp.MustCompile(`\{[^{}]*\\p[1-9]`)
)

// readTimed reads SubRip, and WebVTT that looks like it.
func readTimed(text string, vtt bool) (out []line) {
	var cur *line
	for l := range strings.SplitSeq(text, "\n") {
		m := timing.FindStringSubmatch(l)
		switch {
		case m != nil:
			// the number of the line, when no empty one came before it
			if cur != nil {
				if before, last, ok := cutLast(cur.text); ok && isNumber(last) {
					cur.text = before
				}
			}
			out = append(out, line{start: timeOf(m[1:5]), end: timeOf(m[5:9])})
			cur = &out[len(out)-1]
		case strings.TrimSpace(l) == "":
			cur = nil
		case cur != nil:
			l = strings.TrimSpace(style.ReplaceAllString(l, ""))
			if vtt {
				l = html.UnescapeString(l)
			}
			cur.text = strings.TrimSpace(cur.text + "\n" + l)
		}
	}
	return out
}

func cutLast(text string) (before, last string, ok bool) {
	i := strings.LastIndexByte(text, '\n')
	if i < 0 {
		return "", "", false
	}
	return text[:i], text[i+1:], true
}

// timeOf reads hours, minutes, seconds, and a fraction of a second.
func timeOf(m []string) time.Duration {
	n := func(s string) time.Duration { v, _ := strconv.Atoi(s); return time.Duration(v) }
	return n(m[0])*time.Hour + n(m[1])*time.Minute + n(m[2])*time.Second + n((m[3] + "00")[:3])*time.Millisecond
}

var stationTime = regexp.MustCompile(`^\s*(\d+):(\d{1,2}):(\d{1,2})[.:](\d{1,3})\s*$`)

// readStation reads the dialogues of SubStation Alpha.
func readStation(text string) (out []line) {
	columns := map[string]int{}
	n := 0
	for l := range strings.SplitSeq(text, "\n") {
		key, value, _ := strings.Cut(l, ":")
		switch strings.TrimSpace(key) {
		case "Format": // the last one is that of the dialogues
			clear(columns)
			names := strings.Split(value, ",")
			for i, name := range names {
				columns[strings.TrimSpace(name)] = i
			}
			n = len(names)
		case "Dialogue":
			fields := strings.SplitN(value, ",", max(n, 1))
			start, end, at := column(fields, columns, "Start"), column(fields, columns, "End"), column(fields, columns, "Text")
			a, b := stationTime.FindStringSubmatch(start), stationTime.FindStringSubmatch(end)
			if a == nil || b == nil || drawing.MatchString(at) {
				continue
			}
			at = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(style.ReplaceAllString(at, ""))
			out = append(out, line{start: timeOf(a[1:]), end: timeOf(b[1:]), text: strings.TrimSpace(at)})
		}
	}
	return out
}

func column(fields []string, columns map[string]int, name string) string {
	if i, ok := columns[name]; ok && i < len(fields) {
		return fields[i]
	}
	return ""
}

// escapeVTT leaves its tags to a text whose other signs have a meaning in WebVTT.
func escapeVTT(text string) string {
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
	var b strings.Builder
	at := 0
	for _, m := range kept.FindAllStringIndex(text, -1) {
		b.WriteString(escape(text[at:m[0]]))
		b.WriteString(strings.ToLower(text[m[0]:m[1]]))
		at = m[1]
	}
	b.WriteString(escape(text[at:]))
	return b.String()
}

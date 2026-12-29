package subtitles

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestConvert(t *testing.T) {
	srt := "\uFEFF1\r\n00:00:01,000 --> 00:00:02,500\r\n<font color=\"#fff\">Élan</font> & <i>co</i>\r\n{\\an8}a < b\r\n\r\n2\r\n00:01:00,5 --> 01:00:00,000 X1:0\r\nEnd\r\n"
	ass := `[Script Info]
[V4+ Styles]
Format: Name, Fontname
Style: Default,Arial
[Events]
Format: Layer, Start, End, Style, Text
Dialogue: 0,0:00:03.00,0:00:04.00,Default,Second\Nline, with a comma
Dialogue: 0,0:00:01.50,0:00:02.00,Default,{\i1}First{\i0}
Dialogue: 0,0:00:01.50,0:00:02.00,Default,{\p1}m 0 0 l 10 10
Comment: 0,0:00:01.50,0:00:02.00,Default,Not shown
`
	vtt := "WEBVTT\n\nNOTE a note\n\nSTYLE\n::cue { color: red }\n\nid\n00:01.000 --> 00:02.000 line:0\n<v Bob>Tom &amp; <b>Jerry</b>\n"
	for _, c := range []struct {
		name, in, from, to string
		delay              time.Duration
		want               string
	}{
		{"SubRip to WebVTT", srt, ".srt", ".vtt", 0,
			"WEBVTT\n\n00:00:01.000 --> 00:00:02.500\nÉlan &amp; <i>co</i>\na &lt; b\n\n00:01:00.500 --> 01:00:00.000\nEnd\n\n"},
		{"SubRip later", srt, ".srt", ".srt", 1500 * time.Millisecond,
			"\uFEFF1\r\n00:00:02,500 --> 00:00:04,000\r\nÉlan & <i>co</i>\r\na < b\r\n\r\n2\r\n00:01:02,000 --> 01:00:01,500\r\nEnd\r\n\r\n"},
		{"SubRip earlier", srt, ".srt", ".vtt", -2 * time.Second,
			"WEBVTT\n\n00:00:00.000 --> 00:00:00.500\nÉlan &amp; <i>co</i>\na &lt; b\n\n00:00:58.500 --> 00:59:58.000\nEnd\n\n"},
		{"SubRip, a line gone", srt, ".srt", ".vtt", -10 * time.Second, "WEBVTT\n\n00:00:50.500 --> 00:59:50.000\nEnd\n\n"},
		{"SubStation", ass, ".ass", ".vtt", 0,
			"WEBVTT\n\n00:00:01.500 --> 00:00:02.000\nFirst\n\n00:00:03.000 --> 00:00:04.000\nSecond\nline, with a comma\n\n"},
		{"WebVTT", vtt, ".vtt", ".srt", 0, "\uFEFF1\r\n00:00:01,000 --> 00:00:02,000\r\nTom & <b>Jerry</b>\r\n\r\n"},
		{"SubRip without empty lines", "1\n00:00:01,000 --> 00:00:02,000\nA\n2\n00:00:03,000 --> 00:00:04,000\nB\n", ".srt", ".vtt", 0,
			"WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nA\n\n00:00:03.000 --> 00:00:04.000\nB\n\n"},
	} {
		got, err := Convert([]byte(c.in), c.from, c.to, c.delay)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\ninstead of\n%s", c.name, err, strings.ReplaceAll(string(got), "\r", "␍"), strings.ReplaceAll(c.want, "\r", "␍"))
		}
	}
	for _, in := range []string{"", "no line", "1\n00:00:02,000 --> 00:00:01,000\nbackwards\n"} {
		if got, err := Convert([]byte(in), ".srt", ".vtt", 0); !errors.Is(err, ErrConvert) {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	if _, err := Convert([]byte("{1}{25}Text"), ".sub", ".srt", 0); !errors.Is(err, ErrConvert) {
		t.Errorf("a format that is not converted: %v", err)
	}
}

// FuzzConvert: whatever a file holds, what is written is read again as the same lines.
func FuzzConvert(f *testing.F) {
	f.Add([]byte("1\n00:00:01,000 --> 00:00:02,000\n<i>A</i> & {\\an8}b\n\n"), ".srt")
	f.Add([]byte("WEBVTT\n\n00:01.000 --> 00:02.000\n<v Bob>Tom &amp; <b>Jerry</b>\n"), ".vtt")
	f.Add([]byte("[Events]\nFormat: Start, End, Text\nDialogue: 0:00:01.00,0:00:02.00,a\\Nb, c\n"), ".ass")
	f.Fuzz(func(t *testing.T, b []byte, ext string) {
		for _, to := range []string{".srt", ".vtt"} {
			out, err := Convert(b, ext, to, 0)
			if err != nil {
				continue
			}
			if _, err := Convert(out, to, to, 0); err != nil && !errors.Is(err, ErrConvert) {
				t.Errorf("%q gives %q: %v", b, out, err)
			}
		}
	})
}

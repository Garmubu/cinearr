package subtitles

import (
	"strings"
	"testing"
)

func TestCode(t *testing.T) {
	for in, want := range map[string]string{"fre": "fr", "fra": "fr", "FR": "fr", "fr-FR": "fr", "eng": "en", "pt-BR": "pt-br",
		"por": "pt", "spa": "es", "es-419": "es", "ger": "de", "und": "", "": "", "xyz": "", "French": "fr", "Français": "fr",
		"VFF": "fr", "zh-Hans": "zh", "nob": "no", "Castellano": "es"} {
		if got := Code(in); got != want {
			t.Errorf("Code(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFileLanguage(t *testing.T) {
	type res struct {
		lang      string
		hi, forcd bool
	}
	cases := map[string]res{
		".fr.srt":                     {"fr", false, false},
		".fr.forced.srt":              {"fr", false, true},
		".en.hi.srt":                  {"en", true, false},
		".2.en.srt":                   {"en", false, false},
		".srt":                        {"", false, false},
		"2_English.srt":               {"en", false, false},
		"3_French_Forced.srt":         {"fr", false, true},
		"4_French.SDH.srt":            {"fr", true, false},
		"English [SDH].srt":           {"en", true, false},
		"French (Canada).srt":         {"fr", false, false},
		"Portuguese (Brazil).srt":     {"pt-br", false, false},
		"Brazilian.srt":               {"pt-br", false, false},
		"Spanish (Latin America).srt": {"es", false, false},
		"Chinese (Simplified).ass":    {"zh", false, false},
		"eng.srt":                     {"en", false, false},
		"Movie.2010.1080p.BluRay.x264-GROUP.fre.srt":      {"fr", false, false},
		"Movie.2010.1080p.BluRay.x264-GROUP.srt":          {"", false, false},
		"No Time to Die.srt":                              {"", false, false},
		".ca.srt":                                         {"ca", false, false},
		"Show.S01E02.1080p.WEB.h264-GRP.pt-BR.forced.srt": {"pt-br", false, true},
		"VFF.srt": {"fr", false, false},
	}
	for name, want := range cases {
		lang, hi, forced := FileLanguage(name)
		if (res{lang, hi, forced}) != want {
			t.Errorf("FileLanguage(%q) = %q hi %v forced %v, want %+v", name, lang, hi, forced, want)
		}
	}
}

func TestDetect(t *testing.T) {
	srt := func(lines ...string) []byte {
		var b strings.Builder
		for i, l := range lines {
			b.WriteString(strings.Repeat("x", 0))
			b.WriteString("\n")
			b.WriteString(string(rune('1' + i%9)))
			b.WriteString("\n00:00:01,000 --> 00:00:02,000\n")
			b.WriteString(l)
			b.WriteString("\n")
		}
		return []byte(strings.Repeat(b.String(), 3))
	}
	cases := map[string][]byte{
		"fr": srt("Je ne sais pas ce que tu veux dire.", "C'est pas grave, on y va ensemble.", "Tu es sûr que c'est une bonne idée ?", "Il faut que je parte maintenant, mais je reviens."),
		"en": srt("I don't know what you mean.", "It's fine, we can go together.", "Are you sure that this is a good idea?", "I have to leave now, but I'll be back for you."),
		"es": srt("No sé qué quieres decir.", "Está bien, podemos ir juntos.", "¿Estás seguro de que es una buena idea?", "Tengo que irme ahora, pero vuelvo por ti."),
		"de": srt("Ich weiß nicht, was du meinst.", "Ist schon gut, wir gehen zusammen.", "Bist du sicher, dass das eine gute Idee ist?", "Ich muss jetzt gehen, aber ich bin gleich wieder hier."),
		"it": srt("Non so cosa vuoi dire.", "Va bene, andiamo insieme.", "Sei sicuro che sia una buona idea?", "Devo andare adesso, ma torno subito per te."),
		"ru": srt("Я не знаю, что ты имеешь в виду.", "Всё в порядке, пойдём вместе.", "Ты уверен, что это хорошая идея?"),
		"ja": srt("何を言っているのかわからない。", "大丈夫、一緒に行こう。", "本当にいい考えだと思う？"),
	}
	for want, text := range cases {
		if got := Detect(text); got != want {
			t.Errorf("Detect(%s) = %q", want, got)
		}
	}
	if got := Detect([]byte("1\n00:00:01,000 --> 00:00:02,000\nOK\n")); got != "" {
		t.Errorf("too short a text gave %q", got)
	}
}

// The subtitles of the first wanted language come first, whatever their
// score.
func TestRankFor(t *testing.T) {
	cs := []Candidate{{Language: "en", Score: 90}, {Language: "fr", Score: 40}, {Language: "es", Score: 99}, {Language: "fr", Score: 70}, {Language: "en", Score: 10}}
	RankFor(cs, []string{"fr", "en"})
	var got []string
	for _, c := range cs {
		got = append(got, c.Language+":"+strings.Repeat("|", c.Score/10))
	}
	if want := "fr:|||||||,fr:||||,en:|||||||||,en:|,es:|||||||||"; strings.Join(got, ",") != want {
		t.Errorf("order: %s", strings.Join(got, ","))
	}
}

func TestClose(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"pt", "pt-br", true}, {"fr", "fr", true}, {"no", "da", true}, {"es", "pt", true}, {"fr", "en", false}, {"en", "zh", false}} {
		if got := Close(c.a, c.b); got != c.want {
			t.Errorf("Close(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

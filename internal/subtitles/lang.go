package subtitles

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
)

// Languages of subtitles: the codes Cinearr uses are ISO 639-1 ("fr"),
// with a region only where it changes the subtitles ("pt-br"). They come
// from file names written by people and programs ("2_English.srt",
// "Movie.fre.forced.srt", "French (Canada).srt"), from the tracks of a
// video (ISO 639-2 "fre", BCP 47 "fr-FR"), or from the text itself.

// iso639_2 maps ISO 639-2 codes (bibliographic and terminology) to 639-1.
var iso639_2 = map[string]string{
	"eng": "en", "fre": "fr", "fra": "fr", "spa": "es", "ita": "it", "ger": "de", "deu": "de", "por": "pt",
	"dut": "nl", "nld": "nl", "rus": "ru", "pol": "pl", "tur": "tr", "jpn": "ja", "kor": "ko", "chi": "zh",
	"zho": "zh", "ara": "ar", "swe": "sv", "dan": "da", "nor": "no", "nob": "no", "nno": "no", "fin": "fi",
	"cze": "cs", "ces": "cs", "hun": "hu", "gre": "el", "ell": "el", "heb": "he", "rum": "ro", "ron": "ro",
	"ukr": "uk", "vie": "vi", "tha": "th", "ind": "id", "may": "ms", "msa": "ms", "cat": "ca", "hin": "hi",
	"bul": "bg", "hrv": "hr", "srp": "sr", "slo": "sk", "slk": "sk", "slv": "sl", "est": "et", "lav": "lv",
	"lit": "lt", "ice": "is", "isl": "is", "per": "fa", "fas": "fa", "baq": "eu", "eus": "eu", "glg": "gl",
	"tam": "ta", "tel": "te", "ben": "bn", "urd": "ur", "fil": "tl", "tgl": "tl", "mac": "mk", "mkd": "mk",
	"alb": "sq", "sqi": "sq", "bos": "bs", "geo": "ka", "kat": "ka", "arm": "hy", "hye": "hy", "wel": "cy",
	"cym": "cy", "gle": "ga", "afr": "af", "mal": "ml", "kan": "kn", "mar": "mr", "lat": "la",
}

// languageWords maps language names (English, native and as written by
// releases) to codes.
var languageWords = map[string]string{
	"english": "en", "anglais": "en", "inglés": "en", "ingles": "en", "englisch": "en", "inglese": "en",
	"french": "fr", "français": "fr", "francais": "fr", "francés": "fr", "frances": "fr", "französisch": "fr",
	"francese": "fr", "vf": "fr", "vff": "fr", "vfq": "fr", "vfi": "fr", "vf2": "fr", "vostfr": "fr", "truefrench": "fr",
	"spanish": "es", "español": "es", "espanol": "es", "castellano": "es", "castilian": "es", "espagnol": "es",
	"latino": "es", "italian": "it", "italiano": "it", "italien": "it", "german": "de", "deutsch": "de",
	"allemand": "de", "portuguese": "pt", "português": "pt", "portugues": "pt", "portugais": "pt",
	"brazilian": "pt-br", "brasileiro": "pt-br", "dutch": "nl", "nederlands": "nl", "flemish": "nl",
	"russian": "ru", "русский": "ru", "polish": "pl", "polski": "pl", "turkish": "tr", "türkçe": "tr",
	"turkce": "tr", "japanese": "ja", "日本語": "ja", "korean": "ko", "한국어": "ko", "chinese": "zh",
	"中文": "zh", "mandarin": "zh", "cantonese": "zh", "arabic": "ar", "العربية": "ar", "swedish": "sv",
	"svenska": "sv", "danish": "da", "dansk": "da", "norwegian": "no", "norsk": "no", "finnish": "fi",
	"suomi": "fi", "czech": "cs", "čeština": "cs", "cestina": "cs", "hungarian": "hu", "magyar": "hu",
	"greek": "el", "ελληνικά": "el", "hebrew": "he", "עברית": "he", "romanian": "ro", "română": "ro",
	"romana": "ro", "ukrainian": "uk", "українська": "uk", "vietnamese": "vi", "tiếng": "vi", "thai": "th",
	"indonesian": "id", "malay": "ms", "catalan": "ca", "català": "ca", "hindi": "hi", "bulgarian": "bg",
	"croatian": "hr", "hrvatski": "hr", "serbian": "sr", "srpski": "sr", "slovak": "sk", "slovenian": "sl",
	"estonian": "et", "latvian": "lv", "lithuanian": "lt", "icelandic": "is", "persian": "fa", "farsi": "fa",
	"basque": "eu", "galician": "gl", "tamil": "ta", "telugu": "te", "bengali": "bn", "urdu": "ur",
	"tagalog": "tl", "filipino": "tl", "macedonian": "mk", "albanian": "sq", "bosnian": "bs",
	"georgian": "ka", "armenian": "hy", "welsh": "cy", "irish": "ga", "afrikaans": "af", "malayalam": "ml",
}

// iso639_1 are the two-letter codes accepted as they are.
var iso639_1 = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range iso639_2 {
		m[c] = true
	}
	return m
}()

// Code turns a language as a file, a track or a site writes it into the
// code Cinearr uses, or "" when it is not a language.
func Code(s string) string {
	c := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
	if c == "" || c == "und" || c == "mul" || c == "zxx" || c == "mis" {
		return ""
	}
	if w, ok := languageWords[c]; ok {
		return w
	}
	base, region, _ := strings.Cut(c, "-")
	if two, ok := iso639_2[base]; ok {
		base = two
	} else if !iso639_1[base] {
		return ""
	}
	if base == "pt" && (region == "br" || region == "bra") {
		return "pt-br"
	}
	return base
}

// subtitleToken splits a file name into words.
var subtitleToken = regexp.MustCompile(`[\pL\pN]+`)

// FileLanguage reads the language and the flags of a subtitle file from
// its name: the end of "<video>.fr.forced.srt", or a name given by a
// release ("2_English.srt", "French_Forced.srt", "Portuguese (Brazil).srt",
// "eng.sdh.srt"). The words are read from the end, so that a title
// ("No Time to Die") gives no language. lang is "" when none was found.
func FileLanguage(name string) (lang string, hi, forced bool) {
	name = strings.TrimSuffix(name, extOf(name))
	words := subtitleToken.FindAllString(strings.ToLower(name), -1)
	brazil := false
	for i := len(words) - 1; i >= 0; i-- {
		w := words[i]
		switch w {
		case "forced", "forcé", "forcés", "forces", "forcados", "forzados", "forzati", "erzwungen", "foreign", "signs":
			forced = true
			continue
		case "sdh", "hi", "cc", "hoh", "hearing", "impaired", "malentendants", "sourds", "deaf":
			hi = true
			continue
		case "default", "full", "complete", "subs", "sub", "subtitles", "subtitle", "srt", "ass", "ssa", "vtt", "track", "dialogue", "dialogues":
			continue
		case "brazil", "brasil", "br", "bra":
			brazil = true
			continue
		}
		// a region after the language: "French (Canada)", "en-US", "Spanish
		// (Latin America)"; "ca" or "uk" alone are languages
		if regionWords[w] && languageBefore(words[:i]) {
			continue
		}
		if isNumber(w) {
			continue
		}
		if c := Code(w); c != "" {
			lang = c
			break
		}
		break // any other word: the title or the release, not a language
	}
	if lang == "pt" && brazil {
		lang = "pt-br"
	}
	return lang, hi && !forced, forced
}

// regionWords are the regions and scripts written after a language.
var regionWords = map[string]bool{"canada": true, "ca": true, "canadian": true, "france": true, "spain": true, "españa": true,
	"latin": true, "america": true, "american": true, "lat": true, "la": true, "latam": true, "mexico": true, "méxico": true,
	"simplified": true, "traditional": true, "hans": true, "hant": true, "chs": true, "cht": true, "uk": true, "us": true,
	"gb": true, "portugal": true, "european": true, "eu": true, "be": true, "ch": true, "de": true, "at": true, "it": true,
	"es": true, "fr": true, "tw": true, "hk": true, "cn": true}

// languageBefore reports whether one of the two words before is a language.
func languageBefore(words []string) bool {
	for i := len(words) - 1; i >= 0 && i >= len(words)-2; i-- {
		if Code(words[i]) != "" && !regionWords[words[i]] {
			return true
		}
	}
	return false
}

func extOf(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 && len(name)-i <= 5 {
		return name[i:]
	}
	return ""
}

func isNumber(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// stopwords are frequent short words of each language, used to recognise
// the language of a subtitle whose name does not tell it.
var stopwords = map[string][]string{
	"en": {"the", "you", "and", "to", "is", "it", "that", "what", "of", "this", "in", "me", "we", "have", "your", "do", "don't", "for", "are", "be", "know", "was", "not", "my", "just", "with", "he", "she", "i'm", "it's"},
	"fr": {"je", "vous", "le", "la", "les", "de", "est", "pas", "que", "tu", "un", "une", "et", "il", "c'est", "ce", "ne", "on", "qui", "des", "en", "mais", "pour", "ça", "moi", "nous", "suis", "avec", "dans", "j'ai"},
	"es": {"que", "de", "no", "el", "la", "es", "y", "en", "lo", "un", "por", "qué", "me", "una", "te", "los", "se", "con", "para", "mi", "está", "si", "bien", "pero", "yo", "eso", "las", "más", "esto", "aquí"},
	"it": {"che", "non", "di", "il", "è", "la", "e", "un", "per", "mi", "ti", "una", "sono", "ho", "lo", "ma", "cosa", "si", "con", "io", "questo", "hai", "bene", "del", "gli", "ci", "come", "della", "qui", "anche"},
	"de": {"ich", "die", "der", "und", "nicht", "das", "du", "ist", "sie", "es", "wir", "zu", "ein", "was", "den", "mit", "mir", "hast", "ja", "auf", "dich", "eine", "dass", "mich", "hier", "sind", "aber", "habe", "wie", "noch"},
	"pt": {"que", "não", "de", "o", "a", "é", "e", "um", "eu", "você", "do", "para", "se", "uma", "da", "me", "com", "isso", "os", "está", "em", "no", "na", "mas", "ele", "por", "aqui", "vai", "bem", "meu"},
	"nl": {"ik", "je", "het", "de", "dat", "is", "niet", "een", "en", "wat", "van", "we", "in", "ze", "hij", "op", "te", "zijn", "maar", "die", "voor", "met", "mij", "jij", "er", "hier", "nee", "ja", "dit", "heb"},
	"sv": {"jag", "det", "är", "du", "inte", "att", "en", "och", "har", "vi", "på", "för", "som", "med", "han", "vad", "den", "kan", "mig", "så", "hon", "till", "ska", "här", "om", "var", "dig", "ett", "nej", "bara"},
	"da": {"jeg", "det", "er", "du", "ikke", "at", "en", "og", "har", "vi", "på", "til", "med", "han", "hvad", "den", "kan", "mig", "så", "hun", "skal", "her", "om", "var", "dig", "et", "nej", "bare", "de", "af"},
	"no": {"jeg", "det", "er", "du", "ikke", "at", "en", "og", "har", "vi", "på", "til", "med", "han", "hva", "den", "kan", "meg", "så", "hun", "skal", "her", "om", "var", "deg", "et", "nei", "bare", "de", "av"},
	"pl": {"nie", "to", "się", "w", "i", "na", "jest", "że", "co", "z", "jak", "ja", "tak", "mnie", "do", "ty", "mi", "o", "tu", "ale", "go", "czy", "tylko", "jestem", "wiem", "dobrze", "masz", "już", "tym", "będzie"},
	"ro": {"nu", "să", "de", "e", "și", "în", "la", "ce", "eu", "un", "pe", "o", "mai", "te", "ai", "ca", "am", "cu", "este", "asta", "mă", "tu", "din", "ne", "sunt", "da", "ei", "lui", "fi", "aici"},
	"tr": {"bir", "ve", "bu", "ne", "ben", "da", "de", "sen", "mi", "o", "için", "çok", "var", "değil", "ama", "evet", "hayır", "seni", "beni", "bana", "sana", "gibi", "şey", "daha", "ile", "olarak", "musun", "neden", "nasıl", "burada"},
	"fi": {"on", "ja", "en", "se", "ei", "että", "mitä", "sinä", "minä", "hän", "me", "olen", "oli", "ole", "kun", "nyt", "niin", "mutta", "tämä", "sen", "jos", "vain", "sitä", "kanssa", "täällä", "kyllä", "mikä", "miksi", "olet", "meidän"},
	"cs": {"to", "je", "se", "na", "že", "ne", "a", "v", "jsem", "co", "tak", "ale", "jsi", "mi", "tady", "jak", "by", "s", "ti", "už", "mě", "pro", "jen", "tě", "ano", "proč", "byl", "něco", "taky", "vám"},
	"hu": {"a", "az", "nem", "hogy", "és", "is", "egy", "van", "ez", "meg", "mi", "de", "csak", "már", "te", "én", "itt", "kell", "jó", "mit", "igen", "nekem", "volt", "most", "ha", "azt", "vagy", "még", "olyan", "hol"},
}

// stopIndex maps a word to the languages it belongs to.
var stopIndex = func() map[string][]string {
	m := map[string][]string{}
	for lang, words := range stopwords {
		for _, w := range words {
			m[w] = append(m[w], lang)
		}
	}
	return m
}()

var (
	timingLine = regexp.MustCompile(`(?m)^[\d:,.\->\s]+$`)
	srtTags    = regexp.MustCompile(`<[^>]*>|\{[^}]*\}`)
	wordRe     = regexp.MustCompile(`[\pL']+`)
)

// Detect guesses the language of a subtitle from its text (after
// ToUTF8), or returns "" when it is not sure: the alphabet for the
// languages written in their own (Cyrillic, Arabic, Hebrew, Greek, Thai,
// Korean, Japanese, Chinese), else the most frequent short words.
func Detect(content []byte) string {
	if len(content) > 256<<10 {
		content = content[:256<<10]
	}
	text := srtTags.ReplaceAllString(timingLine.ReplaceAllString(string(bytes.ToValidUTF8(content, nil)), " "), " ")
	scripts := map[string]int{}
	letters := 0
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		letters++
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			scripts["ru"]++
			if strings.ContainsRune("іїєґ", unicode.ToLower(r)) {
				scripts["uk"] += 20
			}
		case unicode.Is(unicode.Arabic, r):
			scripts["ar"]++
		case unicode.Is(unicode.Hebrew, r):
			scripts["he"]++
		case unicode.Is(unicode.Greek, r):
			scripts["el"]++
		case unicode.Is(unicode.Thai, r):
			scripts["th"]++
		case unicode.Is(unicode.Hangul, r):
			scripts["ko"]++
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			scripts["ja"] += 3 // Japanese mixes kana with Chinese characters
		case unicode.Is(unicode.Han, r):
			scripts["zh"]++
		}
	}
	if letters < 50 {
		return ""
	}
	if best, n := top(scripts); n > letters/3 {
		if best == "ru" && scripts["uk"] > 0 {
			return "uk"
		}
		return best
	}
	counts := map[string]int{}
	total := 0
	for _, w := range wordRe.FindAllString(strings.ToLower(text), -1) {
		total++
		for _, lang := range stopIndex[w] {
			counts[lang]++
		}
	}
	best, n := top(counts)
	second := 0
	for lang, c := range counts {
		if lang != best && c > second {
			second = c
		}
	}
	// enough evidence, and clearly ahead of the next language
	if total < 30 || n < total/10 || n*10 < second*13 {
		return ""
	}
	return best
}

// closeLanguages are the languages Detect may take for one another.
var closeLanguages = [][]string{{"da", "no", "sv"}, {"es", "pt", "gl", "ca"}, {"cs", "sk"}, {"hr", "sr", "bs", "sl"}, {"ru", "uk", "bg"}, {"zh", "ja"}}

// Close reports whether two language codes are the same language (a
// region aside) or languages Detect may confuse.
func Close(a, b string) bool {
	a, _, _ = strings.Cut(a, "-")
	b, _, _ = strings.Cut(b, "-")
	if a == b {
		return true
	}
	for _, g := range closeLanguages {
		ina, inb := false, false
		for _, l := range g {
			ina, inb = ina || l == a, inb || l == b
		}
		if ina && inb {
			return true
		}
	}
	return false
}

func top(m map[string]int) (string, int) {
	best, n := "", 0
	for k, v := range m {
		if v > n || (v == n && k < best) {
			best, n = k, v
		}
	}
	return best, n
}

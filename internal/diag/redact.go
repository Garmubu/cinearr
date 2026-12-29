package diag

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// Secrets and personal data are removed from the log, the diagnostic and
// the error messages shown in reports. The rules follow Sonarr's
// CleanseLogMessage: keys, passwords and tokens, tracker passkeys,
// credentials in URLs, user names in home folder paths and e-mail
// addresses. On top of them, every address found in a text is read part by
// part (Redactor.address), for the keys that nothing announces.

var secretWords = []string{"pass", "key", "token", "cookie", "secret", "pin", "auth", "sid", "rss", "2fa", "otp", "hash",
	"user", "login", "mail", "account", "uid", "session", "pid"}

// IsSecret reports whether a parameter or setting name holds a secret or
// personal data.
func IsSecret(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "infohash":
		return false
	case "u", "tp": // the user and the key, in the feeds of IPTorrents
		return true
	}
	for _, w := range secretWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// A Redactor cleans the texts and the addresses. Known are secrets it is
// told about (a password, the name of an account): they are also hidden
// where an address holds them.
type Redactor struct{ Known map[string]bool }

// RedactURL hides the secrets of an address. The site stays readable.
func RedactURL(raw string) string { return Redactor{}.URL(raw) }

// RedactText hides secrets and personal data that may appear in free text
// (log lines, error messages, reports).
func RedactText(s string) string { return Redactor{}.Text(s) }

// URL is RedactURL with the secrets known.
func (r Redactor) URL(raw string) string { return applyRules(r.address(raw)) }

// Text is RedactText with the secrets known.
func (r Redactor) Text(s string) string {
	return applyRules(anyAddress.ReplaceAllStringFunc(s, r.address))
}

// Value cleans the value of a field of the settings or of a data file. When
// its name says that it is a secret, only its length is left.
func (r Redactor) Value(name, s string) string {
	name = strings.ToLower(name)
	address := strings.HasSuffix(name, "url")
	switch {
	case s == "" || strings.HasSuffix(name, "hash") && torrentHash.MatchString(s):
		return s
	case IsSecret(name),
		// the name of a member, for some lists
		address && !strings.ContainsAny(s, ".:/"),
		// a field of a site, whose name says nothing
		strings.HasPrefix(name, "settings.") && !strings.Contains(s, "://") && looksLikeKey(s):
		return fmt.Sprintf("*** (%d characters)", len(s))
	case address || name == "host":
		return r.URL(s)
	}
	return r.Text(s)
}

var torrentHash = regexp.MustCompile(`^(?:[0-9A-Fa-f]{40}|[0-9A-Fa-f]{64})$`)

func applyRules(s string) string {
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

var (
	// an address in a text; the slashes of a JSON text may be escaped
	anyAddress = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9+.-]*:\\*/\\*/(?:[^\s"<>/@]*@)?|magnet:\?)[^\s"'<>]+`)
	scheme     = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:\\*/\\*/`)
	port       = regexp.MustCompile(`:[0-9]*$`)
)

// address hides the name and the password written before the site, then the
// secrets of the path and of the parameters. The address is neither parsed
// nor written again: what is not a secret stays as it is, even in an
// address that is not valid.
func (r Redactor) address(raw string) string {
	start := scheme.FindString(raw)
	rest := raw[len(start):]
	if start != "" || !strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "magnet:") {
		site := upTo(rest, `/?#\`)
		at := strings.LastIndexByte(site, '@')
		// a password may hold the signs that end a site
		if at >= 0 {
			at = strings.LastIndexByte(upTo(rest, "?"), '@')
		} else if strings.Contains(site, ":") && site[0] != '[' && !port.MatchString(site) {
			at = strings.LastIndexByte(rest, '@')
		}
		if at >= 0 {
			start, rest = start+"***@", rest[at+1:]
		}
		site = upTo(rest, `/?#\`)
		start, rest = start+r.site(site), rest[len(site):]
	}
	path := upTo(rest, "?#")
	return start + r.parts(path, `/;\`) + r.parts(rest[len(path):], "?#&;")
}

// site hides the name of an account in the name of a site, such as
// name.server.provider.org.
func (r Redactor) site(s string) string {
	labels := strings.Split(s, ".")
	for i := range len(labels) - 2 {
		if r.Known[labels[i]] {
			labels[i] = "***"
		}
	}
	return strings.Join(labels, ".")
}

// upTo returns the start of s, up to the first of the signs.
func upTo(s, signs string) string {
	if i := strings.IndexAny(s, signs); i >= 0 {
		return s[:i]
	}
	return s
}

// parts cleans the parts of a path, or of the parameters, between signs.
func (r Redactor) parts(s, signs string) string {
	var b strings.Builder
	last := ""
	for s != "" {
		p := upTo(s, signs)
		switch path := signs[0] == '/'; {
		case path && last == "indexers": // the name of an indexer of Jackett
			b.WriteString(p)
		case path && p != "" && announced.MatchString(last):
			b.WriteString("***")
		default:
			b.WriteString(r.part(p))
		}
		if s = s[len(p):]; s != "" {
			b.WriteByte(s[0])
			s = s[1:]
		}
		last = p
	}
	return b.String()
}

// announced is the part of a path before the name of an account or a key:
// /users/<name>/lists, /passkey/<key>.
var announced = regexp.MustCompile(`(?i)^(?:users?|members?|profiles?|(?:api|pass|rss|auth)_?key|torrent_pass|token|password)$`)

// part cleans a part of an address: a value, or name=value.
func (r Redactor) part(s string) string {
	name, value, named := strings.Cut(s, "=")
	if !named {
		name, value = "", s
	}
	start := s[:len(s)-len(value)]
	plain, err := url.QueryUnescape(value)
	if err != nil {
		plain = value
	}
	switch {
	case value == "" || strings.HasPrefix(plain, "urn:bt"): // the hash of a magnet link
	case named && IsSecret(name) || r.Known[plain] || looksLikeKey(plain) && !scheme.MatchString(plain):
		return start + "***"
	case scheme.MatchString(plain):
		if clean := r.address(plain); clean != plain {
			return start + strings.ReplaceAll(url.QueryEscape(clean), "%2A", "*")
		}
	}
	return s
}

var (
	lettersAndDigits = regexp.MustCompile(`[A-Za-z0-9]+`)
	uuid             = regexp.MustCompile(`(?i)[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
	picture          = regexp.MustCompile(`(?i)^[^.]+\.(?:jpe?g|png|webp|svg|gif)$`)
	releaseWords     = regexp.MustCompile(`(?i)s\d{1,4}(?:e\d{1,4})+|\d{3,4}[pi]|[xh]26[45]`)
)

// looksLikeKey reports whether a part of an address may be a key: a long
// run of letters and digits, or signs that keep going from the ones to the
// others. A word, a number, the name of a release or of a picture is not.
func looksLikeKey(s string) bool {
	if picture.MatchString(s) {
		return false
	}
	if uuid.MatchString(s) {
		return true
	}
	s = releaseWords.ReplaceAllString(s, "")
	changes := 0
	for _, run := range lettersAndDigits.FindAllString(s, -1) {
		digits := 0
		for i := range len(run) {
			k := kind(run[i])
			if k == '0' {
				digits++
			}
			// a capital letter, then small ones: a word
			if i > 0 && k != kind(run[i-1]) && (k != 'a' || run[i-1] <= '9') {
				changes++
			}
		}
		if len(run) >= 32 || len(run) >= 16 && digits > 0 && digits < len(run) {
			return true
		}
	}
	return len(s) >= 10 && changes >= 4 && 5*changes > len(s) && !strings.Contains(s, " ")
}

// kind is the class of a letter ('a', 'A') or of a digit ('0').
func kind(c byte) byte {
	switch {
	case c <= '9':
		return '0'
	case c <= 'Z':
		return 'A'
	}
	return 'a'
}

// rule replaces what a pattern matches ("${1}" keeps the name of the
// secret, the value becomes "***").
type rule struct {
	re   *regexp.Regexp
	with string
}

var rules = []rule{
	// credentials in URLs: scheme://user:password@host
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@"']+:[^/\s@"']+@`), "${1}***@"},
	// name=value pairs (query strings, cookies, form bodies)
	{regexp.MustCompile(`(?i)\b(\w*?(?:api_?key|apikey|passkey|passw(?:or)?d|pass|pwd|token|authkey|auth|torrent_pass|rsskey|secret|session|sid|uid|pid|user(?:name)?|login|cookie))=([^&\s"';,]+)`), "${1}=***"},
	// JSON fields: "password": "…", "apiKey": "…", "username": "…"
	{regexp.MustCompile(`(?i)("[^"]*?(?:password|passwd|key|passkey|token|secret|cookie|username|user|login|authkey|sid|pid|email|mail)"\s*:\s*)"[^"]*"`), `${1}"***"`},
	// HTTP headers
	{regexp.MustCompile(`(?i)\b(authorization|cookie|set-cookie|x-api-key|api-key)(\s*[:=]\s*)[^\r\n]+`), "${1}${2}***"},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9._~+/=-]{8,}`), "${1} ***"},
	// JSON web tokens (TMDB read access tokens)
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]+`), "***"},
	// tracker announce URLs: /announce/<passkey>, /<passkey>/announce
	{regexp.MustCompile(`(?i)(announce(?:\.php)?(?:/|%2f|\?passkey=|%3fpasskey%3d))[a-z0-9]{16,}`), "${1}***"},
	{regexp.MustCompile(`(?i)((?:^|[^a-z0-9%])|%2f)[a-z0-9]{16,}((?:/|%2f)announce)`), "${1}***${2}"},
	// passkeys in the path of a link: /rss/<32 hex>/…, /download/42/<32 hex>
	{regexp.MustCompile(`(?i)(://[^\s"'<>]*/)[0-9a-f]{32}([/?"'\s]|$)`), "${1}***${2}"},
	// members of the sites of the import lists
	{regexp.MustCompile(`(?i)((?:^|[/\s"'])(?:www\.)?letterboxd\.com/)[^/\s"'<>?#]+(/(?:watchlist|lists?|films|likes|diary|rss)\b|/?(?:[\s"'<>?#]|$))`), "${1}***${2}"},
	{regexp.MustCompile(`(?i)((?:^|[/\s"'])(?:www\.)?mdblist\.com/lists/)[^/\s"'<>?#]+`), "${1}***"},
	// user names in home folders: C:\Users\<name>\, /home/<name>/, /Users/<name>/
	{regexp.MustCompile(`(?i)\b([a-z]:(?:\\\\|\\|/)(?:users|documents and settings)(?:\\\\|\\|/))[^\\/"'\r\n]+`), "${1}***"},
	{regexp.MustCompile(`(/(?:home|Users)/)[^/"'\s]+`), "${1}***"},
	// e-mail addresses
	{regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+@([a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,})\b`), "***@${1}"},
}

var anyURL = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)(?:[^/\s"'<>@]*@)?([^/\s"'<>?#]*)[^\s"'<>]*`)

// RedactLinks is RedactText for a message kept or shown out of the log:
// every link is also cut down to its site, since the path of a download
// link often holds a key that no rule can tell.
func RedactLinks(s string) string {
	return RedactText(anyURL.ReplaceAllString(s, "${1}${2}"))
}

// redactWriter cleans every log line before writing it.
type redactWriter struct{ w io.Writer }

func (r redactWriter) Write(p []byte) (int, error) {
	if _, err := r.w.Write([]byte(RedactText(string(p)))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Command site builds the page that presents Cinearr (site/), in every
// language of the application, as static files for GitHub Pages:
//
//	go run ./tools/site                     # into dist/site, with the releases of GitHub
//	go run ./tools/site -releases list.json # with a saved answer of GET /releases
//
// The version and the download links come from the published releases, so
// the page is built again after each one (.github/workflows/pages.yml).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cinearr/internal/i18n"
	"cinearr/internal/update"
)

const repo = "https://github.com/Garmubu/cinearr"

func main() {
	log.SetFlags(0)
	out := flag.String("out", "dist/site", "folder written")
	base := flag.String("base", "https://garmubu.github.io/cinearr/", "address of the published page")
	file := flag.String("releases", "", "saved answer of GET /releases, instead of a request to GitHub")
	flag.Parse()
	list, err := releases(*file)
	if err == nil {
		err = build(".", *out, *base, list)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// releases reads the published releases, with the token of GitHub Actions
// when there is one.
func releases(file string) ([]update.Release, error) {
	var list []update.Release
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		return list, json.Unmarshal(data, &list)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/Garmubu/cinearr/releases?per_page=50", nil)
	if err != nil {
		return nil, err
	}
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("releases: HTTP %d", resp.StatusCode)
	}
	return list, json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&list)
}

// language is one version of the page: English at the root, the others in
// a folder of their own.
type language struct {
	Tag  string // for lang and hreflang: "pt-BR"
	Name string
	Path string // "" or "fr/"
	code string
	dict map[string]string
}

func languages(dir string) ([]language, error) {
	var out []language
	for _, l := range i18n.Languages {
		x := language{Tag: l.Code, Name: l.Name, code: l.Code}
		if a, b, ok := strings.Cut(l.Code, "-"); ok {
			x.Tag = a + "-" + strings.ToUpper(b)
		}
		if l.Code != "en" {
			x.Path = l.Code + "/"
			data, err := os.ReadFile(filepath.Join(dir, "locales", l.Code+".json"))
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &x.dict); err != nil {
				return nil, fmt.Errorf("%s: %w", l.Code, err)
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// t translates an English text; a missing one stops the build.
func (l language) t(s string) string {
	if l.code == "en" {
		return s
	}
	v := l.dict[s]
	if v == "" {
		panic(fmt.Errorf("%s: no translation of %q", l.code, s))
	}
	return v
}

func (l language) tf(s string, args ...any) string { return fmt.Sprintf(l.t(s), args...) }

// size writes a size: 5.1 MB, 5,1 Mo.
func (l language) size(bytes int64) string {
	v, unit := float64(bytes)/(1<<20), "MB"
	if v >= 1024 {
		v, unit = v/1024, "GB"
	}
	s := fmt.Sprintf("%.1f", v)
	if v >= 100 {
		s = fmt.Sprintf("%.0f", v)
	}
	if l.code != "en" {
		s = strings.Replace(s, ".", ",", 1)
	}
	if l.code == "fr" {
		unit = unit[:1] + "o"
	}
	return s + "\u00a0" + unit
}

type page struct {
	Lang      language
	Languages []language
	Root      string // way back to the root of the site
	Base      string
	Repo      string
	Version   string // latest stable version, "" when there is none
	Demo      []demo
	Credits   []credit
	Systems   []system
	Quick     []quick
	Thanks    []link
}

type (
	demo struct {
		State, Verdict string
		Name           []string
		Why            string
	}
	credit struct {
		Role, Name, Text string
		Beta             bool
		Link             string
	}
	system struct {
		ID, Name string
		Files    []file
	}
	file struct{ Name, URL, Size string }
	// quick is the file the main button gives to a system.
	quick struct{ OS, URL, Label string }
	link  struct{ Name, URL string }
)

// thanks: the projects the README credits.
var thanks = []link{
	{"Radarr", "https://github.com/Radarr/Radarr"},
	{"Sonarr", "https://github.com/Sonarr/Sonarr"},
	{"Prowlarr", "https://github.com/Prowlarr/Prowlarr"},
	{"Cardigann", "https://github.com/cardigann/cardigann"},
	{"Bazarr", "https://github.com/morpheus65535/bazarr"},
	{"subliminal", "https://github.com/Diaoul/subliminal"},
	{"VLC", "https://www.videolan.org/vlc/"},
	{"MPC-HC", "https://github.com/clsid2/mpc-hc"},
	{"mpv", "https://mpv.io"},
	{"uosc", "https://github.com/tomasklaen/uosc"},
}

// latest returns the highest stable release and the highest beta, when it
// is newer than the stable one.
func latest(list []update.Release) (stable, beta *update.Release) {
	for i := range list {
		r := &list[i]
		if r.Draft || r.Prerelease || update.IsBeta(r.Version()) {
			continue
		}
		if stable == nil || update.Newer(r.Version(), stable.Version()) {
			stable = r
		}
	}
	beta = update.LatestBeta(list)
	if beta != nil && stable != nil && !update.Newer(beta.Version(), stable.Version()) {
		beta = nil
	}
	return stable, beta
}

// content fills a page. What it says of Cinearr is what the latest stable
// version does; the last credit is what the beta adds.
func content(l language, all []language, base string, stable, beta *update.Release) page {
	t := l.t
	p := page{Lang: l, Languages: all, Base: base, Repo: repo, Root: "./", Thanks: thanks}
	if l.Path != "" {
		p.Root = "../"
	}
	// the answer of the manual search of docs/screenshots/manual-search.png
	name := func(s string) []string { return strings.Split(s, ".") }
	p.Demo = []demo{
		{"chosen", t("Chosen"), name("Night.of.the.Living.Dead.1968.1080p.BluRay.x264-OPEN"), t("Best quality of the profile, many seeds")},
		{"accepted", t("Accepted"), name("Night.of.the.Living.Dead.1968.720p.WEB-DL.x264-OPEN"), t("Good, but the quality is lower")},
		{"refused", t("Refused"), name("Night.of.the.Living.Dead.1968.1080p.BluRay.x264-FREE"), l.tf("Abnormally small (%s): probably a fake", l.size(120<<20))},
		{"refused", t("Refused"), name("Night.of.the.Living.Dead.1968.HDCAM.x264-CAM"), t("Quality CAM not allowed by the profile")},
	}
	p.Credits = []credit{
		{Role: t("Discover"), Name: t("Films and series"), Text: t("See what is trending or popular, then add a film, whole seasons or single episodes. The information comes from TMDB.")},
		{Role: t("Search"), Name: t("Hundreds of torrent sites"), Text: t("Public and private sites, or your own Torznab feeds. Each one can go through the proxy of your VPN. Animes are also searched by their episode number.")},
		{Role: t("Choice"), Name: t("Your quality profile"), Text: t("Quality, size, language and seeds decide which release is downloaded.")},
		{Role: t("Download"), Name: t("Your torrent client"), Text: t("qBittorrent, Transmission, Deluge or µTorrent. Without any of them, the integrated client (beta) downloads by itself. An optional cross-seed also shares your downloads on your other trackers.")},
		{Role: t("Safety"), Name: t("Checked before and after"), Text: t("Fake releases, executables, scripts and password traps are refused.")},
		{Role: t("Subtitles"), Name: t("In your languages"), Text: t("Found on many providers and saved next to the video.")},
		{Role: t("Library"), Name: t("Tidy folders"), Text: t("Files you add by hand are picked up, better versions replace the old ones and removed files go to a recycle bin. A mark shows what you have watched.")},
		{Role: t("Playback"), Name: t("Its own player, or yours"), Text: t("The Cinearr player puts late subtitles back in sync and finds others during the film. VLC, MPC-HC and mpv work too: the films stay ordinary video files.")},
		{Role: t("At home"), Name: t("No account, no telemetry"), Text: t("Cinearr runs on your computer. With Docker, it runs on a NAS or a home server and opens in a browser, with a login.")},
	}
	if beta != nil {
		p.Credits = append(p.Credits, credit{Beta: true, Link: releasePage(beta), Role: t("In beta"),
			Name: l.tf("Version %s", beta.Version()),
			Text: t("Files checked more closely: a fake video is refused, and only the film and its subtitles enter the library. The downloads page also shows how much you have shared, and which site each torrent comes from.")})
	}

	get := func(label, asset string) file {
		if stable != nil {
			if a := stable.Asset(strings.ReplaceAll(asset, "VERSION", stable.Version())); a != nil {
				return file{label, a.URL, l.size(a.Size)}
			}
		}
		return file{label, releasePage(stable), ""} // the macOS files come after the others
	}
	setup, linux := get(t("Installer"), update.SetupName("VERSION")), get("x64", "Cinearr-VERSION-linux-x64.tar.gz")
	p.Systems = []system{
		{"windows", "Windows", []file{setup,
			get(t("Portable, x64"), "Cinearr-VERSION-windows-x64-portable.zip"),
			get(t("Portable, ARM64"), "Cinearr-VERSION-windows-arm64-portable.zip")}},
		{"macos", "macOS", []file{
			get(t("Apple silicon (M1 and later)"), "Cinearr-VERSION-macos-apple-silicon.dmg"),
			get("Intel", "Cinearr-VERSION-macos-intel.dmg")}},
		{"linux", "Linux", []file{linux, get("ARM64", "Cinearr-VERSION-linux-arm64.tar.gz")}},
	}
	label := func(os string) string { return l.tf("Download for %s", os) }
	p.Quick = []quick{
		{"windows", setup.URL, label("Windows")},
		{"macos", "#macos", label("macOS")}, // a browser does not tell the processor of a Mac
		{"linux", linux.URL, label("Linux")},
	}
	if stable != nil {
		p.Version = stable.Version()
	}
	return p
}

func releasePage(r *update.Release) string {
	if r == nil {
		return repo + "/releases"
	}
	return repo + "/releases/tag/" + r.Tag
}

// build writes the site of the repository root into out.
func build(root, out, base string, list []update.Release) (err error) {
	defer func() {
		if e, ok := recover().(error); ok { // a missing translation
			err = e
		}
	}()
	dir := filepath.Join(root, "site")
	all, err := languages(dir)
	if err != nil {
		return err
	}
	stable, beta := latest(list)
	source, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return err
	}
	base = strings.TrimSuffix(base, "/") + "/"
	for _, l := range all {
		tmpl, err := template.New("page").Funcs(template.FuncMap{"t": l.t, "tf": l.tf}).Parse(string(source))
		if err != nil {
			return err
		}
		var b strings.Builder
		if err := tmpl.Execute(&b, content(l, all, base, stable, beta)); err != nil {
			return err
		}
		if err := write(filepath.Join(out, filepath.FromSlash(l.Path), "index.html"), []byte(b.String())); err != nil {
			return err
		}
	}
	for to, from := range map[string]string{
		"site.css":            "site/site.css",
		"site.js":             "site/site.js",
		"fonts/archivo.woff2": "site/fonts/archivo.woff2",
		"fonts/OFL.txt":       "site/fonts/OFL.txt",
		"icon.svg":            "web/static/icon.svg",
		"icon.png":            "packaging/icons/icon-512.png",
		// the screenshots that only show demonstration data
		"manual-search.png": "docs/screenshots/manual-search.png",
		"downloads.png":     "docs/screenshots/downloads.png",
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(from)))
		if err != nil {
			return err
		}
		if err := write(filepath.Join(out, filepath.FromSlash(to)), data); err != nil {
			return err
		}
	}
	return nil
}

func write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

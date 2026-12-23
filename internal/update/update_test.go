package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.2.0", "0.1.0", true}, {"v0.1.1", "0.1.0", true}, {"1.0.0", "0.9.9", true}, {"0.10.0", "0.9.0", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"0.2.0", "dev", false}, {"x", "0.1.0", false},
		{"0.2.0-rc1", "0.1.0", true},
	} {
		if got := Newer(c.latest, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestLatestAndDownload(t *testing.T) {
	setup := []byte("MZ fake installer")
	sum := sha256.Sum256(setup)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/me/cinearr/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v0.2.0","html_url":"https://example.org/r","assets":[
				{"name":"Cinearr-Setup-0.2.0.exe","browser_download_url":"%[1]s/setup"},
				{"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]}`, srv.URL)
		case "/setup":
			_, _ = w.Write(setup)
		case "/sums":
			fmt.Fprintf(w, "%s  cinearr_0.2.0_linux_amd64.tar.gz\n%s  Cinearr-Setup-0.2.0.exe\n", sha(nil), hex.EncodeToString(sum[:]))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldBase, oldRepo := APIBase, Repo
	APIBase, Repo = srv.URL, "me/cinearr"
	defer func() { APIBase, Repo = oldBase, oldRepo }()

	ctx := context.Background()
	r, err := Latest(ctx)
	if err != nil || r.Version() != "0.2.0" {
		t.Fatalf("%+v %v", r, err)
	}
	a := r.Asset(SetupName("0.2.0"))
	if a == nil {
		t.Fatal("setup asset not found")
	}
	want, err := Checksum(ctx, *r, a.Name)
	if err != nil || want != hex.EncodeToString(sum[:]) {
		t.Fatalf("checksum %q %v", want, err)
	}
	dest := filepath.Join(t.TempDir(), "setup.exe")
	if err := Download(ctx, *a, want, dest); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != string(setup) {
		t.Fatal("content")
	}
	if err := Download(ctx, *a, sha([]byte("other")), dest); err == nil {
		t.Fatal("tampered file accepted")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("tampered file kept")
	}
	Repo = "me/none"
	if _, err := Latest(ctx); err == nil {
		t.Fatal("missing repository accepted")
	}
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// The order of the two channels: a stable comes after all its betas.
func TestOrder(t *testing.T) {
	order := []string{"0.8.0", "0.9.0_1", "0.9.0_2", "0.9.0_10", "0.9.0", "0.9.1_1", "0.9.1", "0.10.0_1", "1.0.0"}
	for i := range order {
		for j := range order {
			if got := Newer(order[j], order[i]); got != (j > i) {
				t.Errorf("Newer(%s, %s) = %v", order[j], order[i], got)
			}
		}
	}
	for _, v := range []string{"0.9.0_0", "0.9.0_", "0.9.0_x", "0.9.0_01", "0.9_1", "dev", "", "0.9.0__1"} {
		if _, ok := parse(v); ok {
			t.Errorf("%q accepted", v)
		}
	}
	if !IsBeta("v0.9.0_1") || IsBeta("0.9.0") || IsBeta("dev") {
		t.Error("IsBeta")
	}
	if Newer("0.9.0_1", "dev") || Newer("dev", "0.9.0_1") {
		t.Error("a local build is never offered an update")
	}
}

// The channel by default follows the version: beta for a beta installed by
// hand, stable otherwise; a chosen channel is kept.
func TestChannel(t *testing.T) {
	for _, c := range []struct{ setting, current, want string }{
		{"", "0.8.0", Stable}, {"", "0.9.0_1", Beta}, {"", "dev", Stable},
		{Beta, "0.8.0", Beta}, {Stable, "0.9.0_2", Stable}, {"other", "0.9.0_2", Beta},
	} {
		if got := Channel(c.setting, c.current); got != c.want {
			t.Errorf("Channel(%q, %q) = %s", c.setting, c.current, got)
		}
	}
}

// The latest beta among the releases of GitHub (testdata/releases.json:
// the real list of the repository, with betas published as the release
// workflow publishes them): not a draft, not another kind of pre-release,
// not a stable.
func TestLatestBeta(t *testing.T) {
	b, err := os.ReadFile("testdata/releases.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/me/cinearr/releases":
			if r.URL.Query().Get("per_page") != "50" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			_, _ = w.Write(b)
		case "/repos/me/cinearr/releases/latest":
			fmt.Fprint(w, `{"tag_name":"v0.8.0","prerelease":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldBase, oldRepo := APIBase, Repo
	APIBase, Repo = srv.URL, "me/cinearr"
	defer func() { APIBase, Repo = oldBase, oldRepo }()

	ctx := context.Background()
	r, err := LatestFor(ctx, Beta)
	if err != nil || r.Version() != "0.9.0_10" || r.Asset(SetupName(r.Version())) == nil {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := LatestFor(ctx, Stable); err != nil || r.Version() != "0.8.0" {
		t.Fatalf("stable: %+v %v", r, err)
	}
	// no beta published: ErrNoBeta
	var list []Release
	_ = json.Unmarshal(b, &list)
	stables := list[5:]
	if LatestBeta(stables) != nil {
		t.Fatal("a stable taken for a beta")
	}
	b, _ = json.Marshal(stables)
	if _, err := LatestFor(ctx, Beta); !errors.Is(err, ErrNoBeta) {
		t.Fatal(err)
	}
	if SetupName("0.9.0_1") != "Cinearr-Setup-0.9.0_1.exe" {
		t.Fatal(SetupName("0.9.0_1"))
	}
}

// What each channel offers: a stable installation never a beta, a beta
// installation only a newer beta.
func TestOffers(t *testing.T) {
	var stable, beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/me/cinearr/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v%s"}`, stable)
		case "/repos/me/cinearr/releases":
			fmt.Fprintf(w, `[{"tag_name":"v%s","prerelease":false},{"tag_name":"v%s","prerelease":true}]`, stable, beta)
		}
	}))
	defer srv.Close()
	oldBase, oldRepo := APIBase, Repo
	APIBase, Repo = srv.URL, "me/cinearr"
	defer func() { APIBase, Repo = oldBase, oldRepo }()
	for _, c := range []struct{ channel, current, stable, beta, want string }{
		{Beta, "0.9.0_3", "0.9.0", "0.9.0_3", ""},        // the stable of the beta is out, no new beta
		{Beta, "0.9.0_3", "0.9.0", "0.9.1_1", "0.9.1_1"}, // a new beta
		{Stable, "0.9.0", "0.9.0", "0.9.1_1", ""},        // a stable installation sees no beta
		{Stable, "0.8.0", "0.9.0", "0.9.1_1", "0.9.0"},   // nor the betas when a stable is newer
		{Beta, "0.9.0_1", "0.8.0", "0.9.0_2", "0.9.0_2"},
		{Beta, "0.9.0", "0.9.0", "0.9.0_4", ""}, // a beta older than the installed stable
		{Beta, "0.8.0", "0.8.0", "", ""},        // no beta published
	} {
		stable, beta = c.stable, c.beta
		r, newer, err := Check(context.Background(), c.channel, c.current)
		got := ""
		if newer {
			got = r.Version()
		}
		if err != nil || got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}

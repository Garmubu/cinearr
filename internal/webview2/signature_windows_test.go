package webview2

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func signature(t *testing.T, path string) error {
	t.Helper()
	p, _ := syscall.UTF16PtrFromString(path)
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	return signedByMicrosoft(path, h)
}

// Only a whole program signed by Microsoft is run.
func TestSignature(t *testing.T) {
	version, dll := installed()
	if dll == "" {
		t.Skip("no WebView2 here")
	}
	t.Logf("WebView2 %s", version)
	if err := signature(t, dll); err != nil {
		t.Errorf("signed by Microsoft: %v", err)
	}
	b, err := os.ReadFile(dll)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	b[len(b)/2] ^= 1
	changed := filepath.Join(dir, "changed.dll")
	if err := os.WriteFile(changed, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := signature(t, changed); err == nil {
		t.Error("a modified file was accepted")
	} else {
		t.Log(err)
	}
	own, _ := os.Executable()
	if err := signature(t, own); err == nil {
		t.Error("a file without signature was accepted")
	} else {
		t.Log(err)
	}
	// signed, by somebody else
	for _, other := range []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files\Mozilla Firefox\firefox.exe`} {
		if _, err := os.Stat(other); err != nil {
			continue
		}
		if err := signature(t, other); err == nil {
			t.Errorf("%s was accepted", other)
		} else {
			t.Log(err)
		}
	}
}

// What was downloaded is not run unless it is the installer of Microsoft.
func TestInstallRefused(t *testing.T) {
	defer func(u string) { installerURL = u }(installerURL)
	ran := filepath.Join(t.TempDir(), "ran")
	t.Setenv("CINEARR_TEST_RAN", ran)
	own, _ := os.Executable()
	program, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	body, status := program, http.StatusOK
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	defer s.Close()
	installerURL = s.URL
	if err := Install(context.Background()); err == nil {
		t.Error("a program without signature was run")
	} else {
		t.Log(err)
	}
	body = []byte("not a program")
	if err := Install(context.Background()); err == nil {
		t.Error("a text was run")
	}
	status = http.StatusNotFound
	if err := Install(context.Background()); err == nil {
		t.Error("an error page was run")
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the program downloaded was started")
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "cinearr-webview2-*")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
}

func TestMain(m *testing.M) {
	if ran := os.Getenv("CINEARR_TEST_RAN"); ran != "" { // started by TestInstallRefused
		_ = os.WriteFile(ran, nil, 0o644)
		return
	}
	m.Run()
}

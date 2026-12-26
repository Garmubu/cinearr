package webview2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// installerURL is the permanent address Microsoft gives for the small
// installer of WebView2 (the "Evergreen Bootstrapper", about 2 MB), which
// downloads the version made for the computer. The tests change it.
var installerURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

const installerLimit = 32 << 20

// Install downloads the installer of WebView2, checks that it comes from
// Microsoft and runs it without any window. It needs no administrator
// rights: WebView2 is then installed for the user. When ctx ends, the
// download stops, but an installer already started goes on by itself.
func Install(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "cinearr-webview2-")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "MicrosoftEdgeWebview2Setup.exe")
	if err := download(ctx, installerURL, path); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	cmd, err := startSigned(path, "/silent", "/install")
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
		_ = os.RemoveAll(dir)
	}()
	select {
	case err = <-done:
	case <-ctx.Done():
		return fmt.Errorf("still being installed: %w", ctx.Err())
	}
	if Installed() != "" {
		return nil
	}
	if err == nil {
		err = errors.New("not found once installed")
	}
	return fmt.Errorf("installer: %w", err)
}

func download(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, installerLimit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > installerLimit {
		err = errors.New("installer too large")
	}
	return err
}

// startSigned starts the program path when it is signed by Microsoft. The
// file is held from the check to the start: nothing can change it between.
func startSigned(path string, args ...string) (*exec.Cmd, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)
	if err := signedByMicrosoft(path, h); err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, cmd.Start()
}

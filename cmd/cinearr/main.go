// Cinearr: indexers, film search, downloads through the user's torrent client, subtitles
// and playback in a single executable.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"cinearr/internal/api"
	"cinearr/internal/app"
	"cinearr/internal/auth"
	"cinearr/internal/desktop"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/store"
	"cinearr/web"
)

func main() {
	dataDir := flag.String("data", "", "data folder (default: user folder, or ./data next to the executable)")
	listen := flag.String("listen", "", "listen address (default 127.0.0.1:<port>)")
	noWindow := flag.Bool("no-window", false, "do not open a window (server mode)")
	browser := flag.Bool("browser", false, "open in the default browser instead of a dedicated window")
	debugMode := flag.Bool("debug", false, "detailed log: every request to the sites, TMDB and the torrent client (secrets hidden)")
	version := flag.Bool("version", false, "print the version and exit")
	resetPassword := flag.Bool("reset-password", false, "server mode: put back the account admin / admin (to be changed at the next login) and exit")
	healthcheck := flag.Bool("healthcheck", false, "check that the Cinearr listening on -listen (default 127.0.0.1:7979) answers, for the HEALTHCHECK of Docker; exit status 0 or 1")
	prepareWindow := flag.Bool("prepare-window", false, "Windows: install what the window of Cinearr needs when it is missing, then exit (used by the installer)")
	flag.Parse()
	if *version {
		fmt.Println(api.Version)
		return
	}
	if *healthcheck {
		os.Exit(checkHealth(*listen))
	}
	if *prepareWindow && desktop.Engine() != "" {
		return
	}

	dir := *dataDir
	if dir == "" {
		dir = os.Getenv("CINEARR_DATA") // the Docker image: /config
	}
	if dir == "" {
		dir = store.DataDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal(err)
	}
	if *resetPassword {
		if err := auth.Reset(dir); err != nil {
			fatal(err)
		}
		fmt.Println("The account is back to admin / admin; a new password is asked at the next login.")
		return
	}
	logger, closeLog := diag.Setup(dir, *debugMode)
	defer closeLog()
	if *prepareWindow {
		desktop.PrepareWindow(logger.Printf)
		return
	}
	defer func() {
		if r := recover(); r != nil {
			diag.ReportPanic("main", r)
			desktop.Alert(i18n.T("Cinearr stopped"), i18n.Tf("Unexpected error: %v\n\nThe details are in %s", r, filepath.Join(dir, diag.CrashFile)))
			os.Exit(2)
		}
	}()
	logger.Printf("==== Cinearr %s — %s/%s — data: %s", api.Version, runtime.GOOS, runtime.GOARCH, dir)
	if report, when := diag.CrashReport(); report != "" {
		logger.Printf("a crash was recorded on %s (see %s)", when.Format("2006-01-02 15:04"), diag.CrashFile)
	}

	st, err := store.Open(dir)
	if err != nil {
		fatal(err)
	}
	settings := st.Settings()
	i18n.SetLanguage(settings.UILanguage)
	if settings.Debug && !*debugMode {
		diag.SetDebug(true)
	}
	if e := desktop.Engine(); e != "" {
		logger.Printf("window: %s", e)
	} else {
		logger.Printf("window: nothing found to draw it")
	}
	addr := *listen
	if addr == "" {
		port := settings.Port
		if port == 0 {
			port = 7979
		}
		addr = fmt.Sprintf("127.0.0.1:%d", port)
	}
	url := "http://" + strings.Replace(addr, "0.0.0.0", "127.0.0.1", 1) + "/"
	if strings.HasPrefix(addr, ":") {
		url = "http://127.0.0.1" + addr + "/"
	}
	// server mode: listening on the network, or in Docker (CINEARR_SERVER=1)
	docker := os.Getenv("CINEARR_SERVER") == "1"
	serverMode := docker || !isLoopback(addr)
	if serverMode {
		*noWindow = true
		logger.Printf("server mode: the interface asks for a user name and password")
	}

	// single instance: if Cinearr already runs, just show it
	if alreadyRunning(url) {
		if serverMode {
			logger.Printf("Cinearr is already running on %s", url)
			return
		}
		// its window, when it shows one (Windows), or a new one
		if !*browser && desktop.ShowWindow(dir) {
			logger.Printf("Cinearr is already running, showing its window")
			return
		}
		logger.Printf("Cinearr is already running, opening the window")
		if w := openUI(context.Background(), url, dir, *browser, logger); w != nil {
			w.Stay()
		}
		return
	}
	// a window left open by a Cinearr that stopped (for an update, for
	// instance) shows an interface that no longer answers: it is closed, so
	// that only the new one is shown
	ownWindow := !*noWindow && !*browser && !serverMode
	if ownWindow && desktop.CloseWindows(dir, 5*time.Second) {
		logger.Printf("window: closed a window left by a previous run")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil && serverMode {
		fatal(err) // a server keeps its address
	}
	if err != nil {
		// port taken by something else: fall back to a random local port
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fatal(err)
		}
		url = "http://" + ln.Addr().String() + "/"
	}

	var account *auth.Manager
	if serverMode {
		if account, err = auth.Open(dir); err != nil {
			fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := app.New(st, logger)
	if account != nil {
		a.ReportRecovery(account.Recovered)
	}
	diag.Go("download monitoring", func() { a.Run(ctx) })

	apiServer := &api.Server{App: a, UI: web.Files(), Quit: cancel, ForceDebug: *debugMode,
		AllowAnyHost: serverMode, ServerMode: serverMode, Docker: docker, Auth: account}
	srv := &http.Server{Handler: apiServer.Handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: logger}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("server: %v", err)
			cancel()
		}
	}()
	logger.Printf("Cinearr %s started on %s (data: %s)", api.Version, url, dir)

	if !*noWindow {
		go func() {
			if w := openUI(ctx, url, dir, *browser, logger); w != nil && w.Wait() {
				logger.Printf("window closed, stopping")
				cancel()
				return
			}
			// a tab of the browser, or a window it handed to an already
			// running process: follow the interface heartbeat instead
			watchHeartbeat(ctx, apiServer, cancel, logger)
		}()
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM) // SIGTERM: Docker, the end of the session
	select {
	case <-sig:
	case <-ctx.Done():
	}
	// the window goes with the server (stopped by an update, for instance);
	// the API keeps answering meanwhile, so the updater waits for both
	if ownWindow && desktop.CloseWindows(dir, 5*time.Second) {
		logger.Printf("window closed")
	}
	shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	_ = srv.Shutdown(shutdown)
	a.Close()
}

// checkHealth asks GET /api/health of the Cinearr listening on listen and
// returns the exit status: 0 when it answers, 1 otherwise.
func checkHealth(listen string) int {
	if listen == "" {
		listen = "127.0.0.1:7979"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(strings.Trim(host, "[]"), port) + "/api/health")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "health check:", resp.Status)
		return 1
	}
	return 0
}

// isLoopback reports whether a listen address only accepts connections
// from this computer ("127.0.0.1:7979", "localhost:7979", "[::1]:7979").
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// watchHeartbeat stops the application once the interface has not called
// the API for a while (window or browser tab closed).
func watchHeartbeat(ctx context.Context, s *api.Server, cancel context.CancelFunc, logger *log.Logger) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if last := s.LastSeen(); !last.IsZero() && time.Since(last) > 90*time.Second {
				logger.Printf("interface closed, stopping")
				cancel()
				return
			}
		}
	}
}

func alreadyRunning(url string) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(url + "api/ping")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return strings.Contains(string(b), `"cinearr"`)
}

// openUI opens the dedicated window, or the default browser as a fallback.
// It returns the window when one was created.
func openUI(ctx context.Context, url, dir string, useBrowser bool, logger *log.Logger) *desktop.Window {
	if !useBrowser {
		w, err := desktop.OpenWindow(url, dir, logger.Printf)
		if err == nil {
			return w
		}
		if ctx.Err() != nil {
			return nil // stopped meanwhile
		}
		logger.Printf("dedicated window unavailable (%v), opening the browser", err)
	}
	if err := desktop.OpenBrowser(url); err != nil {
		logger.Printf("open %s in your browser", url)
	}
	return nil
}

func fatal(err error) {
	diag.Printf("fatal error: %v", err)
	fmt.Fprintln(os.Stderr, "Cinearr :", err)
	desktop.Alert(i18n.T("Cinearr cannot start"), err.Error())
	os.Exit(1)
}

//go:build !darwin

package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cinearr/internal/instance"
	"cinearr/internal/store"
)

// Started again by a test, the test program is Cinearr itself, whose data
// take a while to open.
func TestMain(m *testing.M) {
	if s := os.Getenv("CINEARR_TEST_SLOW"); s != "" {
		slow, _ := time.ParseDuration(s)
		openStore = func(dir string) (*store.Store, error) {
			fmt.Println("opening the data")
			time.Sleep(slow)
			return store.Open(dir)
		}
		if limit, err := time.ParseDuration(os.Getenv("CINEARR_TEST_LIMIT")); err == nil {
			answerLimit = limit
		}
		main()
		return
	}
	os.Exit(m.Run())
}

// computer is a data folder and the windows seen on the screen.
type computer struct {
	t       *testing.T
	data    string
	port    int
	windows string // Linux: a folder with a file for each window of the false browser
	started []*started
}

type started struct {
	*exec.Cmd
	done chan struct{}
	out  *os.File
}

func newComputer(t *testing.T) *computer {
	dir, err := os.MkdirTemp("", "cinearr-instance-é-")
	if err != nil {
		t.Fatal(err)
	}
	c := &computer{t: t, data: filepath.Join(dir, "data"), windows: filepath.Join(dir, "windows")}
	t.Cleanup(func() {
		for _, p := range c.started {
			_ = p.Process.Kill()
			<-p.done
			p.out.Close()
		}
		for i := 0; os.RemoveAll(dir) != nil && i < 40; i++ { // WebView2 ends after Cinearr
			time.Sleep(250 * time.Millisecond)
		}
	})
	for _, d := range []string{c.data, c.windows} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.port = ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	c.write(filepath.Join(c.data, "settings.json"), fmt.Sprintf(`{"port": %d, "uiLanguage": "fr"}`, c.port))
	// a window for as long as its file is there
	c.write(filepath.Join(c.windows, "google-chrome"), "#!/bin/sh\nw="+c.windows+"/window-$$\n: > $w\nwhile [ -e $w ]; do /bin/sleep 0.1; done\n")
	return c
}

func (c *computer) write(path, content string) {
	c.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		c.t.Fatal(err)
	}
}

// click starts Cinearr; its data take slow to open.
func (c *computer) click(slow string, args ...string) *started {
	c.t.Helper()
	out, err := os.CreateTemp(c.windows, "output-")
	if err != nil {
		c.t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], append([]string{"-data", c.data}, args...)...)
	// no network: every request goes to a proxy that is not there
	cmd.Env = append(os.Environ(), "CINEARR_TEST_SLOW="+slow, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1")
	if runtime.GOOS != "windows" {
		cmd.Env = append(cmd.Env, "PATH="+c.windows)
	}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		c.t.Fatal(err)
	}
	p := &started{cmd, make(chan struct{}), out}
	go func() { _ = cmd.Wait(); close(p.done) }()
	c.started = append(c.started, p)
	return p
}

func (p *started) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *started) said(what string) bool {
	b, _ := os.ReadFile(p.out.Name())
	return strings.Contains(string(b), what)
}

func (c *computer) wait(what string, ok func() bool) {
	c.t.Helper()
	for end := time.Now().Add(90 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			log, _ := os.ReadFile(filepath.Join(c.data, "cinearr.log"))
			c.t.Fatalf("%s: never\n%s", what, log)
		}
	}
}

// count counts the servers started on these data since the beginning.
func (c *computer) count() int {
	b, _ := os.ReadFile(filepath.Join(c.data, "cinearr.log"))
	return strings.Count(string(b), " started on http")
}

func (c *computer) answers() bool {
	return alreadyRunning(fmt.Sprintf("http://127.0.0.1:%d/", c.port))
}

// alone checks that one server was started, with that many windows.
func (c *computer) alone(windows int) {
	c.t.Helper()
	time.Sleep(500 * time.Millisecond) // one too many would have the time to open
	if s, w := c.count(), c.shown(); s != 1 || w != windows {
		log, _ := os.ReadFile(filepath.Join(c.data, "cinearr.log"))
		c.t.Fatalf("%d servers started and %d windows, not 1 and %d\n%s", s, w, windows, log)
	}
}

// Three clicks during a slow start open one Cinearr, with one window; the
// click that comes later shows it.
func TestThreeClicks(t *testing.T) {
	c := newComputer(t)
	clicks := []*started{c.click("3s"), c.click("3s"), c.click("3s")}
	c.wait("one Cinearr left, with its window", func() bool {
		n := 0
		for _, p := range clicks {
			if p.running() {
				n++
			}
		}
		return n == 1 && c.answers() && c.shown() > 0
	})
	c.alone(1)
	opened := 0
	for _, p := range clicks {
		if p.said("opening the data") {
			opened++
		}
	}
	if opened != 1 {
		t.Fatalf("%d processes opened the data", opened)
	}
	time.Sleep(5 * time.Second) // the window is no longer the one of these clicks
	late := c.click("0s")
	if runtime.GOOS == "windows" {
		<-late.done
		c.alone(1)
		return
	}
	c.wait("a window of the browser", func() bool { return !late.running() && c.shown() == 2 })
	c.alone(2)
}

// A Cinearr ended by force leaves its place, even during its start: to the
// one that waits, or to the next.
func TestTakesThePlace(t *testing.T) {
	c := newComputer(t)
	first := c.click("1h")
	c.wait("the first opens the data", func() bool { return first.said("opening the data") })
	second := c.click("0s")
	time.Sleep(time.Second)
	if c.count() != 0 || !second.running() {
		t.Fatal("the second did not wait")
	}
	_ = first.Process.Kill()
	c.wait("the second takes the place of the first", func() bool { return c.answers() && c.shown() == 1 })
	_ = second.Process.Kill()
	<-second.done
	third := c.click("0s")
	c.wait("the third starts", func() bool { return c.answers() && c.count() == 2 })
	if !third.running() {
		t.Fatal("the third stopped")
	}
}

// Two data folders are two Cinearr. A port taken by another program is
// replaced, and the next click finds the one used instead.
func TestOtherFolderAndPort(t *testing.T) {
	a, b := newComputer(t), newComputer(t)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", b.port))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = http.Serve(ln, http.NotFoundHandler()) }()
	defer ln.Close()
	a.click("0s", "-no-window")
	a.wait("the first folder", a.answers)
	first := b.click("1s")
	second := b.click("1s")
	b.wait("the second folder", func() bool { return b.count() == 1 && first.running() != second.running() && b.shown() == 1 })
	b.alone(1)
	if !a.answers() || a.count() != 1 {
		t.Fatal("the first folder no longer answers")
	}
}

// A Cinearr that never answers is not waited for without end.
func TestNoAnswer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("its message waits for a click")
	}
	t.Setenv("CINEARR_TEST_LIMIT", "1s")
	c := newComputer(t)
	first := c.click("1h")
	c.wait("the first opens the data", func() bool { return first.said("opening the data") })
	second := c.click("0s")
	<-second.done
	if second.ProcessState.ExitCode() != 1 || !second.said("Cinearr est déjà ouvert mais ne répond pas") {
		b, _ := os.ReadFile(second.out.Name())
		t.Fatalf("exit status %d: %s", second.ProcessState.ExitCode(), b)
	}
}

// A data folder that cannot be locked does not stop Cinearr.
func TestFolderNotLocked(t *testing.T) {
	c := newComputer(t)
	if err := os.Mkdir(filepath.Join(c.data, instance.File), 0o755); err != nil {
		t.Fatal(err)
	}
	c.click("0s", "-no-window")
	c.wait("Cinearr starts", c.answers)
}

// In server mode, a second Cinearr on the same data opens nothing.
func TestServerTwice(t *testing.T) {
	c := newComputer(t)
	listen := fmt.Sprintf("0.0.0.0:%d", c.port)
	first, second := c.click("1s", "-listen", listen), c.click("1s", "-listen", listen)
	c.wait("one server", func() bool { return c.answers() && first.running() != second.running() })
	c.alone(0)
}

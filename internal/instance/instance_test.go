package instance

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Started again by a test, the test program is another Cinearr that has the
// folder.
func TestMain(m *testing.M) {
	if dir := os.Getenv("CINEARR_TEST_TAKE"); dir != "" {
		p, err := Take(dir)
		p.Tell(Running{URL: "http://127.0.0.1:1/"})
		fmt.Println(err)
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

func TestTake(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, File), []byte(`{"url":"http://127.0.0.1:7979/"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Take(dir)
	if err != nil {
		t.Fatalf("a file left by a previous Cinearr: %v", err)
	}
	if r, ok := Read(dir); ok {
		t.Fatalf("the previous one still answers: %+v", r)
	}
	if _, err := Take(dir); !errors.Is(err, ErrTaken) {
		t.Fatalf("taken twice: %v", err)
	}
	opened := time.Now().Round(0)
	p.Tell(Running{URL: "http://127.0.0.1:51337/a/much/longer/address", Opened: opened})
	p.Tell(Running{URL: "http://127.0.0.1:51337/", Opened: opened})
	if r, ok := Read(dir); !ok || r.URL != "http://127.0.0.1:51337/" || !r.Opened.Equal(opened) {
		t.Fatalf("told: %+v %v", r, ok)
	}
	p.Leave()
	p.Tell(Running{URL: "http://127.0.0.1:51337/"}) // its window opened too late
	if r, ok := Read(dir); ok {
		t.Fatalf("it stops, but still answers: %+v", r)
	}
	if _, err := Take(dir); !errors.Is(err, ErrTaken) {
		t.Fatalf("it stops, but did not end: %v", err)
	}
	other, err := Take(t.TempDir())
	if err != nil {
		t.Fatalf("another folder: %v", err)
	}
	other.Free()
	p.Free()
	if p, err = Take(dir); err != nil {
		t.Fatalf("given back: %v", err)
	}
	p.Free()
}

// A folder that cannot be locked is not one that is taken: Cinearr starts.
func TestNoLock(t *testing.T) {
	p, err := Take(filepath.Join(t.TempDir(), "missing"))
	if p != nil || err == nil || errors.Is(err, ErrTaken) {
		t.Fatalf("%v %v", p, err)
	}
	p.Tell(Running{URL: "x"})
	p.Leave()
	p.Free()
}

// A Cinearr ended by force gives its folder back, and its file is not in the
// way of the next one.
func TestKilled(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "CINEARR_TEST_TAKE="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "<nil>\n" {
		t.Fatalf("the other process: %q", line)
	}
	if _, err := Take(dir); !errors.Is(err, ErrTaken) {
		t.Fatalf("not taken: %v", err)
	}
	if _, ok := Read(dir); !ok {
		t.Fatal("what the other process told cannot be read")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	var p *Place
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if p, err = Take(dir); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("after the end of the process: %v", err)
	}
	p.Free()
}

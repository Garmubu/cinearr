// Command licenses writes the licences of the works that the executables of Cinearr
// hold besides its own code: the Go standard library and the modules of go.mod.
// The text goes with every published file (tools/release/package.sh, Dockerfile).
//
//	go run ./tools/licenses [-systems linux,windows,darwin] > THIRD-PARTY-LICENSES.txt
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func main() {
	systems := flag.String("systems", strings.Join(all, ","), "those the executables are for")
	flag.Parse()
	if err := write(os.Stdout, strings.Split(*systems, ",")); err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

var all = []string{"linux", "windows", "darwin"}

// work is something compiled into Cinearr that is not part of it.
type work struct {
	name, version, dir string
}

// works lists them: Go first, then the modules used on at least one of the systems.
func works(systems []string) ([]work, error) {
	root, err := goCommand("", "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	modules := map[string]work{}
	for _, system := range systems {
		out, err := goCommand(system, "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", "cinearr/cmd/...")
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(out) {
			if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 3 {
				modules[f[0]] = work{f[0], f[1], f[2]}
			}
		}
	}
	list := []work{{"Go", runtime.Version(), strings.TrimSpace(root)}}
	return append(list, slices.SortedFunc(maps.Values(modules), func(a, b work) int { return cmp.Compare(a.name, b.name) })...), nil
}

func goCommand(system string, args ...string) (string, error) {
	c := exec.Command("go", args...)
	c.Env = append(os.Environ(), "CGO_ENABLED=0")
	if system != "" {
		c.Env = append(c.Env, "GOOS="+system)
	}
	var problem bytes.Buffer
	c.Stderr = &problem
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w\n%s", args[0], err, problem.String())
	}
	return string(out), nil
}

// texts are the files of a module that its licence asks to keep.
var texts = regexp.MustCompile(`(?i)^(licen[cs]e|copying|copyright|notice|patents|attrib)`)

func write(w io.Writer, systems []string) error {
	list, err := works(systems)
	if err != nil {
		return err
	}
	b := bufio.NewWriter(w)
	fmt.Fprintf(b, "Cinearr is distributed under the GNU General Public License, version 3 (LICENSE).\n"+
		"It also holds the works below, each under its own licence.\n\n")
	for _, x := range list {
		fmt.Fprintf(b, "  %s %s\n", x.name, x.version)
	}
	for _, x := range list {
		entries, err := os.ReadDir(x.dir)
		if err != nil {
			return err
		}
		found := false
		for _, e := range entries {
			if e.IsDir() || !texts.MatchString(e.Name()) || strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			text, err := os.ReadFile(filepath.Join(x.dir, e.Name()))
			if err != nil {
				return err
			}
			found = true
			fmt.Fprintf(b, "\n%s\n%s %s: %s\n%[1]s\n\n%[5]s\n", strings.Repeat("=", 80), x.name, x.version, e.Name(), strings.TrimSpace(string(text)))
		}
		if !found {
			return fmt.Errorf("%s has no licence in %s", x.name, x.dir)
		}
	}
	return b.Flush()
}

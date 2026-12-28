package portmap

import (
	"os/exec"
	"strings"
	"testing"
)

// The router found is one of those the command of the system lists.
func TestGateway(t *testing.T) {
	out, err := exec.Command("route", "print", "-4", "0.0.0.0").Output()
	if err != nil {
		t.Skip(err)
	}
	a, ok := gateway()
	t.Logf("found: %v %v\n%s", a, ok, out)
	if ok && !strings.Contains(string(out), a.String()) {
		t.Errorf("%s is not in the routes", a)
	}
	if !ok && strings.Count(string(out), "0.0.0.0") > 3 {
		t.Error("no router found")
	}
}

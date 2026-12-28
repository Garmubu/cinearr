package portmap

import (
	"os/exec"
	"strings"
	"testing"
)

// The router found is the one the command of the system gives.
func TestGateway(t *testing.T) {
	out, err := exec.Command("/sbin/route", "-n", "get", internet.String()).Output()
	if err != nil {
		t.Skip(err)
	}
	want := ""
	for _, l := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "gateway" {
			want = strings.TrimSpace(v)
		}
	}
	a, ok := gateway()
	t.Logf("route: %q, found: %v %v", want, a, ok)
	if got := a.String(); ok != (want != "") || ok && got != want {
		t.Errorf("found %s, want %q", got, want)
	}
}

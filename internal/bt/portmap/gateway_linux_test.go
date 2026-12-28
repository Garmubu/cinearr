package portmap

import (
	"encoding/binary"
	"net/netip"
	"strings"
	"testing"
)

func TestReadRoutes(t *testing.T) {
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		t.Skip("written for a little-endian processor")
	}
	const head = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"
	for name, tc := range map[string]struct{ table, want string }{
		"one router":          {"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\neth0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n", "192.168.1.1"},
		"cable before wifi":   {"wlan0\t00000000\tFE00A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\neth0\t00000000\t0100000A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n", "10.0.0.1"},
		"VPN over the router": {"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\ntun0\t00000000\t00000000\t0001\t0\t0\t0\t00000080\t0\t0\t0\n", ""},
		"down":                {"eth0\t00000000\t0101A8C0\t0002\t0\t0\t100\t00000000\t0\t0\t0\n", ""},
		"no route":            {"", ""},
		"garbage":             {"a b c\nx y z 1 2 3 4 5 6 7 8\n", ""},
	} {
		a, ok := readRoutes(strings.NewReader(head + tc.table))
		if got := a.String(); ok != (tc.want != "") || ok && got != tc.want {
			t.Errorf("%s: %s, %v", name, got, ok)
		}
	}
}

func TestIsPublic(t *testing.T) {
	for a, want := range map[string]bool{"203.0.113.7": true, "8.8.8.8": true, "192.168.1.1": false, "10.1.2.3": false, "100.64.0.1": false, "127.0.0.1": false, "169.254.1.1": false, "0.0.0.0": false} {
		if isPublic(netip.MustParseAddr(a)) != want {
			t.Errorf("%s: %v", a, !want)
		}
	}
}

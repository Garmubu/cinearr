package main

import "testing"

// The server mode starts only when Cinearr listens on the network: the
// desktop application (127.0.0.1, the default) is unchanged.
func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:7979": true, "localhost:7979": true, "[::1]:7979": true, "127.0.0.2:80": true,
		"0.0.0.0:7979": false, ":7979": false, "192.168.1.10:7979": false, "[::]:7979": false, "nas.local:7979": false,
	} {
		if got := isLoopback(addr); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
}

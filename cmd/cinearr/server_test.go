package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

// The health check of the Docker image asks /api/health of the local Cinearr.
func TestCheckHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"status":"ok"}`))
	}))
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	for _, addr := range []string{"127.0.0.1:" + port, "0.0.0.0:" + port, ":" + port} {
		if got := checkHealth(addr); got != 0 {
			t.Errorf("%s: %d", addr, got)
		}
	}
	srv.Close()
	if got := checkHealth("127.0.0.1:" + port); got != 1 {
		t.Fatalf("stopped server: %d", got)
	}
}

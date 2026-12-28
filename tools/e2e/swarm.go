package main

import (
	"encoding/binary"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"cinearr/internal/bt"
	"cinearr/internal/bt/dht"
	"cinearr/internal/bt/portmap"
	"cinearr/internal/bt/portmap/portmaptest"
	"cinearr/internal/torrent"
)

// realTorrent is the .torrent of a release that a real peer seeds: the
// integrated client downloads it for real (fakeTracker serves it at
// /real.torrent).
var realTorrent []byte

const realRelease = "Inception.2010.1080p.BluRay.x264-REAL"

// fakeSwarm shares a release with the integrated client of Cinearr: a seed
// (the client of Cinearr itself, in another session) and a tracker that
// gives its address.
func fakeSwarm(root string) {
	dir := filepath.Join(root, "seed")
	content := filepath.Join(dir, realRelease)
	_ = os.MkdirAll(content, 0o755)
	video, err := os.Create(filepath.Join(content, realRelease+".mkv"))
	if err != nil {
		log.Fatal(err)
	}
	_ = video.Truncate(64 << 20) // the safety check refuses a main video under 50 MB
	_, _ = video.WriteAt([]byte("not really a film"), 4<<20)
	video.Close()
	_ = os.WriteFile(filepath.Join(content, realRelease+".nfo"), []byte("Inception (2010) - e2e release"), 0o644)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	announce := serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers := binary.BigEndian.AppendUint16(net.IPv4(127, 0, 0, 1).To4(), uint16(port))
		_, _ = w.Write(torrent.Encode(map[string]any{"interval": 60, "complete": 1, "incomplete": 0, "peers": peers}))
	}))
	realTorrent, err = bt.MakeTorrent(content, 256<<10, []string{announce + "/announce"})
	if err != nil {
		log.Fatal(err)
	}
	seed := bt.NewSession(filepath.Join(root, "seed-data"), func(string, ...any) {}) // the first line of the output is the E2E one
	seed.Configure(bt.Config{Port: port, RatioLimit: -1, DHT: true})
	dht.Bootstrap = nil // never the real network
	if err := seed.Start(); err != nil {
		log.Fatal(err)
	}
	// a router that opens the ports, never the real one
	router := &portmaptest.Router{UPnP: true}
	if err := router.Start(); err != nil {
		log.Fatal(err)
	}
	portmap.System = router.Network()
	// the DHT of the test: its node is the one Cinearr starts from
	dht.Bootstrap = []string{"127.0.0.1:" + strconv.Itoa(port)}
	if _, err := seed.AddTorrent(realTorrent, bt.AddOptions{SavePath: dir}); err != nil {
		log.Fatal(err)
	}
}

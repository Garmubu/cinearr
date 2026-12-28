package portmap

import (
	"bufio"
	"encoding/binary"
	"io"
	"math/bits"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// gateway is the router that leads to the Internet.
func gateway() (netip.Addr, bool) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return netip.Addr{}, false
	}
	defer f.Close()
	return readRoutes(f)
}

// readRoutes reads /proc/net/route, whose addresses are numbers in the
// order of the processor: the most precise route to the Internet, then the
// one with the lowest metric.
func readRoutes(r io.Reader) (netip.Addr, bool) {
	const up, viaRouter = 1, 2
	a4 := internet.As4()
	to := binary.NativeEndian.Uint32(a4[:])
	best, bestBits, bestMetric := netip.Addr{}, -1, 0
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) < 8 {
			continue
		}
		dest, err1 := strconv.ParseUint(f[1], 16, 32)
		via, err2 := strconv.ParseUint(f[2], 16, 32)
		flags, err3 := strconv.ParseUint(f[3], 16, 32)
		metric, err4 := strconv.Atoi(f[6])
		mask, err5 := strconv.ParseUint(f[7], 16, 32)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || flags&up == 0 || to&uint32(mask) != uint32(dest) {
			continue
		}
		n := bits.OnesCount32(uint32(mask))
		if n < bestBits || n == bestBits && metric >= bestMetric {
			continue
		}
		bestBits, bestMetric, best = n, metric, netip.Addr{}
		if flags&viaRouter != 0 {
			best = netip.AddrFrom4([4]byte(binary.NativeEndian.AppendUint32(nil, uint32(via))))
		}
	}
	return best, best.IsValid()
}

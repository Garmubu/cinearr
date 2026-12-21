//go:build !windows

package mpvipc

import (
	"io"
	"net"
	"os"
	"path/filepath"
)

func address(name string) string { return filepath.Join(os.TempDir(), name+".sock") }

func dial(address string) (io.ReadWriteCloser, error) { return net.Dial("unix", address) }

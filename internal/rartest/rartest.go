// Package rartest writes RAR archives for the tests: the files are stored without
// compression, in one or several volumes, in the format of RAR 4 or of RAR 5.
package rartest

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
)

// File is a file of an archive.
type File struct {
	Name   string
	Data   []byte
	Link   string // it is a symbolic link to there
	Locked bool   // its content has a password
	Dir    bool
	// Damaged gives it a wrong checksum, Size another announced size.
	Damaged bool
	Size    int64
}

// Archive tells how Write writes one.
type Archive struct {
	// Format is 4 or 5 (the default).
	Format int
	// Volume is the size of the content of each volume, 0 for a single one.
	Volume int
	// OldNames names the volumes film.rar, film.r00… instead of film.part01.rar.
	OldNames bool
	// Locked hides the names of the files behind a password.
	Locked bool
}

// Write writes the archive base in the folder dir and returns its volumes.
func (a Archive) Write(dir, base string, files ...File) ([]string, error) {
	var volumes [][]byte
	var out []byte
	room := 0
	open := func() {
		out, room = a.start(len(volumes)), a.Volume
	}
	end := func(last bool) {
		volumes = append(volumes, append(out, a.end(last)...))
	}
	open()
	for _, f := range files {
		rest, sent := f.Data, 0
		if f.Link != "" {
			rest = []byte(f.Link)
		}
		data := rest
		for part := 0; ; part++ {
			n := len(rest)
			if a.Volume > 0 && n > room {
				n = room
			}
			sent += n
			more := n < len(rest)
			// the parts before the last one have a checksum of their own
			sum := crc32.ChecksumIEEE(data)
			if more {
				sum = crc32.ChecksumIEEE(rest[:n])
			}
			if f.Damaged {
				sum++
			}
			out = append(out, a.header(f, data, n, sum, part > 0, more)...)
			out = append(out, rest[:n]...)
			rest, room = rest[n:], room-n
			if !more {
				break
			}
			end(false)
			open()
		}
	}
	end(true)
	var paths []string
	for i, v := range volumes {
		name := base + ".rar"
		switch {
		case len(volumes) == 1:
		case !a.OldNames:
			name = fmt.Sprintf("%s.part%02d.rar", base, i+1)
		case i > 0:
			name = fmt.Sprintf("%s.r%02d", base, i-1)
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, v, 0o600); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}

func (a Archive) start(number int) []byte {
	if a.Format == 4 {
		flags := uint16(0)
		if a.Volume > 0 {
			flags |= 0x01
			if !a.OldNames {
				flags |= 0x10
			}
		}
		if a.Locked {
			flags |= 0x80
		}
		return append([]byte("Rar!\x1a\x07\x00"), block4(0x73, flags, make([]byte, 6))...)
	}
	out := []byte("Rar!\x1a\x07\x01\x00")
	if a.Locked { // version, flags, iterations, salt
		return append(out, block5(4, 0, nil, append([]byte{0, 0, 15}, make([]byte, 16)...), nil)...)
	}
	switch {
	case a.Volume == 0:
		return append(out, block5(1, 0, nil, vint(0), nil)...)
	case number == 0:
		return append(out, block5(1, 0, nil, vint(1), nil)...)
	}
	return append(out, block5(1, 0, nil, append(vint(1|2), vint(uint64(number))...), nil)...)
}

func (a Archive) end(last bool) []byte {
	if a.Format == 4 {
		flags := uint16(0x4000)
		if !last {
			flags |= 1
		}
		return block4(0x7b, flags, nil)
	}
	if last {
		return block5(5, 0, nil, vint(0), nil)
	}
	return block5(5, 0, nil, vint(1), nil)
}

// header is that of n bytes of the file f, whose whole content is data.
func (a Archive) header(f File, data []byte, n int, sum uint32, before, after bool) []byte {
	size := int64(len(data))
	if f.Size != 0 {
		size = f.Size
	}
	if a.Format != 4 {
		return header5(f, uint64(size), n, sum, before, after)
	}
	flags, mode := uint16(0x8000), uint32(0o100644)
	for flag, on := range map[uint16]bool{0x01: before, 0x02: after, 0x04: f.Locked, 0xe0: f.Dir, 0x100: size>>32 != 0} {
		if on {
			flags |= flag
		}
	}
	switch {
	case f.Link != "":
		mode = 0o120777
	case f.Dir:
		mode = 0o040755
	}
	name := strings.ReplaceAll(f.Name, "/", `\`)
	b := binary.LittleEndian.AppendUint32(nil, uint32(n))
	b = binary.LittleEndian.AppendUint32(b, uint32(size))
	b = append(b, 3) // Unix
	b = binary.LittleEndian.AppendUint32(b, sum)
	b = binary.LittleEndian.AppendUint32(b, 0x58210000) // a date
	b = append(b, 29, 0x30)                             // stored
	b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
	b = binary.LittleEndian.AppendUint32(b, mode)
	if size>>32 != 0 {
		b = binary.LittleEndian.AppendUint32(b, 0)
		b = binary.LittleEndian.AppendUint32(b, uint32(size>>32))
	}
	return block4(0x74, flags, append(b, name...))
}

func header5(f File, size uint64, n int, sum uint32, before, after bool) []byte {
	flags := uint64(2) // it has data
	if before {
		flags |= 8
	}
	if after {
		flags |= 0x10
	}
	kind, extra := uint64(4), []byte(nil) // it has a checksum
	if f.Dir {
		kind |= 1
	}
	record := func(b []byte) { extra = append(append(extra, vint(uint64(len(b)))...), b...) }
	if f.Locked { // version, flags, iterations, salt, initialisation vector
		record(append(append(vint(1), 0, 0, 15), make([]byte, 32)...))
	}
	if f.Link != "" {
		record(append(append(append(vint(5), 1, 0), vint(uint64(len(f.Link)))...), f.Link...))
	}
	b := append(vint(kind), vint(size)...)
	b = append(b, vint(0o100644)...)
	b = binary.LittleEndian.AppendUint32(b, sum)
	b = append(append(b, 0, 1), vint(uint64(len(f.Name)))...) // stored, Unix
	return block5(2, flags, extra, append(b, f.Name...), vint(uint64(n)))
}

func block4(kind byte, flags uint16, data []byte) []byte {
	b := binary.LittleEndian.AppendUint16([]byte{kind}, flags)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(data)+7))
	b = append(b, data...)
	return append(binary.LittleEndian.AppendUint16(nil, uint16(crc32.ChecksumIEEE(b))), b...)
}

func block5(kind, flags uint64, extra, data, size []byte) []byte {
	if len(extra) > 0 {
		flags |= 1
	}
	b := append(vint(kind), vint(flags)...)
	if len(extra) > 0 {
		b = append(b, vint(uint64(len(extra)))...)
	}
	b = append(append(append(b, size...), data...), extra...)
	b = append(vint(uint64(len(b))), b...)
	return append(binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(b)), b...)
}

func vint(v uint64) []byte { return binary.AppendUvarint(nil, v) }

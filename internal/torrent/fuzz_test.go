package torrent

import "testing"

// FuzzDecode: whatever is received, it is read or refused.
func FuzzDecode(f *testing.F) {
	for _, s := range []string{"i1e", "3:abc", "l1:ai2ee", "d1:ai1e4:infod4:name1:xee", "9223372036854775807:a", "99999999999999999999:a", "-1:a", "i-e", "d1:a", "d4:infoi1ee", "0:", "llllllll"} {
		f.Add([]byte(s))
	}
	f.Add(build("Film", map[string]int64{"Film.mkv": 1 << 30}))
	f.Fuzz(func(t *testing.T, b []byte) {
		if v, n, err := DecodePrefix(b); err == nil && (n <= 0 || n > len(b) || v == nil && b[0] != 'l') {
			t.Fatalf("%d bytes read of %d: %v", n, len(b), v)
		}
		if info, err := Parse(b); err == nil {
			Inspect(info.Files, []string{".iso"})
		}
	})
}

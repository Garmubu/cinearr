package torrent

import (
	"bytes"
	"sort"
	"strconv"
)

// Decode reads a bencoded value: int64, []byte, []any or map[string]any.
// A dictionary that holds an "info" key also holds, under "\x00info-raw",
// the exact bytes of that value (the info-hash is their SHA-1).
func Decode(data []byte) (any, error) {
	d := &decoder{b: data}
	v, err := d.value()
	if err != nil {
		return nil, err
	}
	return v, nil
}

// DecodePrefix reads the bencoded value at the start of data and returns
// the number of bytes it takes (the data of a ut_metadata message follows
// its dictionary).
func DecodePrefix(data []byte) (any, int, error) {
	d := &decoder{b: data}
	v, err := d.value()
	if err != nil {
		return nil, 0, err
	}
	return v, d.i, nil
}

// Encode writes v in bencode: integers, strings, []byte, lists ([]any,
// []string) and dictionaries (map[string]any, keys sorted). A RawValue is
// written as it is.
func Encode(v any) []byte {
	var b bytes.Buffer
	encode(&b, v)
	return b.Bytes()
}

// RawValue is an already bencoded value (the info dictionary of a torrent).
type RawValue []byte

func encode(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case RawValue:
		b.Write(x)
	case int:
		b.WriteString("i" + strconv.Itoa(x) + "e")
	case int64:
		b.WriteString("i" + strconv.FormatInt(x, 10) + "e")
	case string:
		b.WriteString(strconv.Itoa(len(x)) + ":" + x)
	case []byte:
		b.WriteString(strconv.Itoa(len(x)) + ":")
		b.Write(x)
	case []string:
		b.WriteByte('l')
		for _, s := range x {
			encode(b, s)
		}
		b.WriteByte('e')
	case []any:
		b.WriteByte('l')
		for _, e := range x {
			encode(b, e)
		}
		b.WriteByte('e')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('d')
		for _, k := range keys {
			encode(b, k)
			encode(b, x[k])
		}
		b.WriteByte('e')
	default:
		b.WriteString("0:")
	}
}

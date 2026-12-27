package feed

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func record(sub uint16, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, 0)
	out = binary.BigEndian.AppendUint16(out, typeTableDump2)
	out = binary.BigEndian.AppendUint16(out, sub)
	return append(binary.BigEndian.AppendUint32(out, uint32(len(body))), body...)
}

func asPath(asns ...uint32) []byte {
	out := []byte{flagTransitive, attrASPath, byte(2 + 4*len(asns)), 2, byte(len(asns))}
	for _, asn := range asns {
		out = binary.BigEndian.AppendUint32(out, asn)
	}
	return out
}

func rib(sub uint16, prefix []byte, entries map[uint16][]byte) []byte {
	body := append([]byte{0, 0, 0, 0}, prefix...)
	body = binary.BigEndian.AppendUint16(body, uint16(len(entries)))
	for id := range uint16(3) {
		if attrs, ok := entries[id]; ok {
			body = binary.BigEndian.AppendUint16(body, id)
			body = append(body, 0, 0, 0, 0)
			body = binary.BigEndian.AppendUint16(body, uint16(len(attrs)))
			body = append(body, attrs...)
		}
	}
	return record(sub, body)
}

func replay(t *testing.T, name string) [][]byte {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for len(data) > 0 {
		n := int(binary.BigEndian.Uint16(data[16:]))
		if n > maxMessage || data[18] != 2 {
			t.Fatalf("message of type %d with %d bytes", data[18], n)
		}
		out, data = append(out, data[19:n]), data[n:]
	}
	return out
}

func TestWriteBuildsUpdates(t *testing.T) {
	// Peers 0 and 1 are two sessions of AS65551, peer 2 is a route server.
	index := []byte{0, 0, 0, 0, 0, 0, 0, 3}
	for _, asn := range []uint32{65551, 65551, 64496} {
		index = append(index, 2, 0, 0, 0, 0, 192, 0, 2, 1)
		index = binary.BigEndian.AppendUint32(index, asn)
	}
	otc := []byte{flagOptional | flagTransitive, 35, 4, 0, 0, 0, 1}
	hop := []byte{flagTransitive, 3, 4, 192, 0, 2, 9}
	dump := record(subPeerIndex, index)
	dump = append(dump, rib(subRIB4, []byte{24, 198, 51, 100}, map[uint16][]byte{
		0: append(append(asPath(65551, 65551, 64500), otc...), hop...),
		1: asPath(65551, 64501),
		2: asPath(64502),
	})...)
	dump = append(dump, rib(subRIB4, []byte{24, 203, 0, 113}, map[uint16][]byte{0: asPath(65551, 65551, 64500)})...)
	dump = append(dump, rib(subRIB6, []byte{32, 0x20, 0x01, 0x0d, 0xb8}, map[uint16][]byte{0: asPath(65551)})...)

	dir := t.TempDir()
	name := filepath.Join(dir, "dump")
	if err := os.WriteFile(name, dump, 0o600); err != nil {
		t.Fatal(err)
	}
	counts, err := Write(context.Background(), name, map[string]uint32{
		filepath.Join(dir, "a"): 65551, filepath.Join(dir, "rs"): 64496,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[filepath.Join(dir, "a")]; got != (Count{2, 1}) {
		t.Errorf("got %+v", got)
	}

	update := func(attrs, nlri []byte) []byte {
		return append(append(binary.BigEndian.AppendUint16([]byte{0, 0}, uint16(len(attrs))), attrs...), nlri...)
	}
	attrs := append(asPath(65551, 64500), nextHop4...)
	messages := replay(t, filepath.Join(dir, "a"))
	if len(messages) != 4 {
		t.Fatalf("got %d messages, want one per attribute set and two End-of-RIB", len(messages))
	}
	if want := update(attrs, []byte{24, 198, 51, 100, 24, 203, 0, 113}); !bytes.Equal(messages[0], want) {
		t.Errorf("got  %x\nwant %x", messages[0], want)
	}
	// The path only held the peer itself and is empty now.
	if want := []byte{flagTransitive, attrASPath, 0, flagOptional, attrMPReach}; !bytes.HasPrefix(messages[1][4:], want) {
		t.Errorf("got %x", messages[1])
	}
	rs := replay(t, filepath.Join(dir, "rs"))
	if want := update(append(asPath(64502), nextHop4...), []byte{24, 198, 51, 100}); !bytes.Equal(rs[0], want) {
		t.Errorf("the path of a route server must stay: %x", rs[0])
	}

	if _, err := Write(context.Background(), name, map[string]uint32{filepath.Join(dir, "x"): 64999}); err == nil {
		t.Error("an ASN without routes must be an error")
	}
}

func TestRoutesWithASSetsAreMarked(t *testing.T) {
	set := binary.BigEndian.AppendUint32([]byte{1, 1}, 64501)
	path := asPath(65551, 64500)
	path = append(path, set...)
	path[2] += byte(len(set))
	large := func(values ...uint32) []byte {
		out := []byte{flagOptional | flagTransitive, attrLargeComm, byte(4 * len(values))}
		for _, v := range values {
			out = binary.BigEndian.AppendUint32(out, v)
		}
		return out
	}
	community := large(64496, 1, 2)

	kept := append(asPath(64500), set...)
	kept[2] += byte(len(set))
	marked := large(65536, 9774, 1)
	merged := large(64496, 1, 2, 65536, 9774, 1)
	for name, c := range map[string]struct{ in, want []byte }{
		"set":                {path, append(bytes.Clone(kept), marked...)},
		"set with community": {append(bytes.Clone(path), community...), append(bytes.Clone(kept), merged...)},
		"no set":             {append(asPath(65551, 64500), community...), append(asPath(64500), community...)},
	} {
		if got, ok := normalize(c.in, 65551); !ok || !bytes.Equal(got, c.want) {
			t.Errorf("%s:\ngot  %x\nwant %x", name, got, c.want)
		}
	}
}

func TestLongRunsAreSplit(t *testing.T) {
	var out bytes.Buffer
	nlri := bytes.Repeat([]byte{24, 198, 51, 100}, 3000)
	updates(&out, asPath(64500), nlri, false)
	updates(&out, asPath(64500), bytes.Repeat([]byte{48, 0x20, 1, 0xd, 0xb8, 0, 0}, 2000), true)
	total := out.Len()
	for data := out.Bytes(); len(data) > 0; {
		n := int(binary.BigEndian.Uint16(data[16:]))
		if n > maxMessage || n < 19 {
			t.Fatalf("message with %d bytes", n)
		}
		data = data[n:]
	}
	if total < len(nlri)+14000 {
		t.Errorf("only %d bytes, prefixes are missing", total)
	}
}

func TestReadRejectsOtherFiles(t *testing.T) {
	name := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(name, bytes.Repeat([]byte("no dump "), 10), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(context.Background(), name, nil); err == nil {
		t.Error("no error")
	}
}

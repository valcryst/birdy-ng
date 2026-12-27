// Package feed turns a RIPE RIS table dump into BGP messages that a lab router
// replays, so that it announces the full table of a real network.
package feed

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// ASSetMark is the large community on routes whose path has an AS set. The ASN is
// one for documentation (RFC 5398), so no recorded route has it already.
var ASSetMark = [3]uint32{65536, 9774, 1}

type Count struct{ V4, V6 int }

const (
	typeTableDump2  = 13
	subPeerIndex    = 1
	subRIB4         = 2
	subRIB6         = 4
	maxMessage      = 4096
	attrASPath      = 2
	attrMPReach     = 14
	attrLargeComm   = 32
	flagTransitive  = 0x40
	flagOptional    = 0x80
	flagExtendedLen = 0x10
)

// dropped holds attributes that only make sense on the session the route was
// recorded on. OTC (35) goes too: the lab router adds it itself, and with the
// recorded one it could not announce the route to a peer.
var dropped = map[byte]bool{3: true, 5: true, 9: true, 10: true, attrMPReach: true, 15: true, 17: true, 18: true, 35: true}

var (
	// The replaying router resolves every next hop to a blackhole and announces
	// itself, the values only have to be valid.
	nextHop4 = []byte{flagTransitive, 3, 4, 192, 0, 2, 1}
	nextHop6 = []byte{0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}
)

// table groups prefixes by their attributes, as a router does when it sends.
type table struct {
	asn    uint32
	groups map[string]int
	attrs  []string
	nlri   [][]byte
}

func (t *table) add(attrs, prefix []byte) {
	i, ok := t.groups[string(attrs)]
	if !ok {
		i = len(t.attrs)
		key := string(attrs)
		t.groups[key] = i
		t.attrs = append(t.attrs, key)
		t.nlri = append(t.nlri, nil)
	}
	t.nlri[i] = append(t.nlri[i], prefix...)
}

// Write reads the dump once and writes one feed per file name in targets. The
// values are the ASNs of the peers whose view is wanted.
func Write(ctx context.Context, dump string, targets map[string]uint32) (map[string]Count, error) {
	f, err := os.Open(dump)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var in io.Reader = bufio.NewReaderSize(f, 1<<20)
	if magic, _ := in.(*bufio.Reader).Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		if in, err = gzip.NewReader(in); err != nil {
			return nil, fmt.Errorf("%s: %w", dump, err)
		}
	}

	tables := map[uint32]*[2]table{}
	for _, asn := range targets {
		tables[asn] = &[2]table{{asn: asn, groups: map[string]int{}}, {asn: asn, groups: map[string]int{}}}
	}
	counts, err := read(ctx, bufio.NewReaderSize(in, 1<<20), tables)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dump, err)
	}

	out := map[string]Count{}
	for name, asn := range targets {
		if counts[asn] == (Count{}) {
			return nil, fmt.Errorf("%s has no routes from AS%d", dump, asn)
		}
		if err := write(name, tables[asn]); err != nil {
			return nil, err
		}
		out[name] = counts[asn]
	}
	return out, nil
}

func read(ctx context.Context, r io.Reader, tables map[uint32]*[2]table) (map[uint32]Count, error) {
	counts := map[uint32]Count{}
	var peers []uint32
	var header [12]byte
	var body []byte
	for n := 0; ; n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, err := io.ReadFull(r, header[:]); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		size := binary.BigEndian.Uint32(header[8:])
		if size > 1<<24 {
			return nil, errors.New("not an MRT table dump")
		}
		body = slices.Grow(body[:0], int(size))[:size]
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, err
		}
		if binary.BigEndian.Uint16(header[4:]) != typeTableDump2 {
			continue
		}
		c := &cursor{b: body}
		switch sub := binary.BigEndian.Uint16(header[6:]); sub {
		case subPeerIndex:
			peers = c.peers()
		case subRIB4, subRIB6:
			c.rib(sub == subRIB6, peers, tables, counts)
		}
		if c.short {
			return nil, errors.New("damaged MRT record")
		}
	}
	if peers == nil {
		return nil, errors.New("not an MRT table dump")
	}
	return counts, nil
}

// cursor reads a record. Past the end it returns zeros and sets short.
type cursor struct {
	b     []byte
	short bool
}

func (c *cursor) take(n int) []byte {
	if n > len(c.b) {
		c.short, c.b = true, nil
		return make([]byte, n)
	}
	out := c.b[:n]
	c.b = c.b[n:]
	return out
}

func (c *cursor) u8() byte    { return c.take(1)[0] }
func (c *cursor) u16() uint16 { return binary.BigEndian.Uint16(c.take(2)) }
func (c *cursor) u32() uint32 { return binary.BigEndian.Uint32(c.take(4)) }

func (c *cursor) peers() []uint32 {
	c.take(4)
	c.take(int(c.u16()))
	peers := make([]uint32, c.u16())
	for i := range peers {
		kind := c.u8()
		c.take(4)
		if kind&1 != 0 {
			c.take(16)
		} else {
			c.take(4)
		}
		if kind&2 != 0 {
			peers[i] = c.u32()
		} else {
			peers[i] = uint32(c.u16())
		}
	}
	return peers
}

func (c *cursor) rib(v6 bool, peers []uint32, tables map[uint32]*[2]table, counts map[uint32]Count) {
	c.take(4)
	bits := c.b
	prefix := append([]byte{c.u8()}, c.take((int(firstOr0(bits))+7)/8)...)
	// A network can have several sessions with the collector.
	var done []uint32
	for range c.u16() {
		id := int(c.u16())
		c.take(4)
		attrs := c.take(int(c.u16()))
		if c.short || id >= len(peers) {
			c.short = true
			return
		}
		asn := peers[id]
		t := tables[asn]
		if t == nil || slices.Contains(done, asn) {
			continue
		}
		clean, ok := normalize(attrs, asn)
		if !ok {
			continue
		}
		done = append(done, asn)
		n := counts[asn]
		if v6 {
			t[1].add(clean, prefix)
			n.V6++
		} else {
			t[0].add(clean, prefix)
			n.V4++
		}
		counts[asn] = n
	}
}

func firstOr0(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

// normalize returns the attributes as the peer sends them over iBGP: without
// its own ASN in front, which the lab router adds towards its neighbors. Route
// servers do not add theirs, so there is nothing to remove.
//
// Routes with AS sets get ASSetMark. The lab router keeps them to itself, because
// its neighbors would only reject them (RFC 9774) and log every single one.
func normalize(attrs []byte, asn uint32) ([]byte, bool) {
	out := make([]byte, 0, len(attrs))
	var communities []byte
	sets := false
	c := &cursor{b: attrs}
	for len(c.b) > 0 {
		flags, kind := c.u8(), c.u8()
		size := 0
		if flags&flagExtendedLen != 0 {
			size = int(c.u16())
		} else {
			size = int(c.u8())
		}
		value := c.take(size)
		if c.short {
			return nil, false
		}
		if dropped[kind] {
			continue
		}
		switch kind {
		case attrASPath:
			sets = hasSet(value)
			value = withoutFirst(value, asn)
		case attrLargeComm:
			communities = value
			continue
		}
		out = appendAttr(out, flags, kind, value)
	}
	if sets {
		communities = slices.Clone(communities)
		for _, part := range ASSetMark {
			communities = binary.BigEndian.AppendUint32(communities, part)
		}
	}
	if len(communities) > 0 {
		out = appendAttr(out, flagOptional|flagTransitive, attrLargeComm, communities)
	}
	return out, true
}

func hasSet(path []byte) bool {
	const set = 1
	for len(path) >= 2 {
		if path[0] == set {
			return true
		}
		path = path[min(len(path), 2+4*int(path[1])):]
	}
	return false
}

func appendAttr(out []byte, flags, kind byte, value []byte) []byte {
	if len(value) > 255 {
		out = append(out, flags|flagExtendedLen, kind)
		out = binary.BigEndian.AppendUint16(out, uint16(len(value)))
	} else {
		out = append(out, flags&^flagExtendedLen, kind, byte(len(value)))
	}
	return append(out, value...)
}

func withoutFirst(path []byte, asn uint32) []byte {
	const sequence = 2
	if len(path) < 6 || path[0] != sequence || binary.BigEndian.Uint32(path[2:]) != asn {
		return path
	}
	if path[1] == 1 {
		return path[6:]
	}
	return append([]byte{sequence, path[1] - 1}, path[6:]...)
}

func write(name string, tables *[2]table) (err error) {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	tmp := name + ".partial"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err == nil {
			err = os.Rename(tmp, name)
		} else {
			_ = os.Remove(tmp)
		}
	}()
	z := gzip.NewWriter(f)
	w := bufio.NewWriterSize(z, 1<<16)
	for i := range tables {
		t := &tables[i]
		for g, attrs := range t.attrs {
			updates(w, []byte(attrs), t.nlri[g], i == 1)
		}
	}
	// End-of-RIB for both families (RFC 4724).
	message(w, []byte{0, 0, 0, 0})
	message(w, []byte{0, 0, 0, 6, flagOptional, 15, 3, 0, 2, 1})
	return errors.Join(w.Flush(), z.Close())
}

func updates(w io.Writer, attrs, nlri []byte, v6 bool) {
	const overhead = 19 + 2 + 2
	reach := []byte{0, 2, 1, 16}
	reach = append(append(reach, nextHop6...), 0)
	room := maxMessage - overhead - len(attrs) - len(nextHop4)
	if v6 {
		room = maxMessage - overhead - len(attrs) - 4 - len(reach)
	}
	for len(nlri) > 0 {
		n := 0
		for n < len(nlri) {
			size := 1 + (int(nlri[n])+7)/8
			if n+size > room {
				break
			}
			n += size
		}
		if n == 0 {
			// Attributes that fill a whole message do not occur in practice.
			return
		}
		all := slices.Clone(attrs)
		if v6 {
			all = appendAttr(all, flagOptional, attrMPReach, slices.Concat(reach, nlri[:n]))
		} else {
			all = append(all, nextHop4...)
		}
		body := binary.BigEndian.AppendUint16([]byte{0, 0}, uint16(len(all)))
		body = append(body, all...)
		if !v6 {
			body = append(body, nlri[:n]...)
		}
		message(w, body)
		nlri = nlri[n:]
	}
}

func message(w io.Writer, body []byte) {
	const update = 2
	head := make([]byte, 16, 19)
	for i := range head {
		head[i] = 0xff
	}
	head = binary.BigEndian.AppendUint16(head, uint16(19+len(body)))
	// Errors stay in the bufio.Writer until Flush.
	_, _ = w.Write(append(head, update))
	_, _ = w.Write(body)
}

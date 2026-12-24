package birdcfg

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

const addressBytes = "0123456789abcdefABCDEF:."

type addressLiteral struct {
	kind TokenKind
	end  int
	// problem is set for a prefix that BIRD's grammar reads but then rejects.
	problem string
}

// scanAddressAt recognizes the address at pos with its optional prefix length and
// range; BIRD allows whitespace and comments between all of their parts. Without a
// valid address it consumes nothing, which keeps "face" a word and "6/2" a
// division.
func scanAddressAt(src string, pos int) (addressLiteral, bool) {
	end := pos
	for end < len(src) && strings.IndexByte(addressBytes, src[end]) >= 0 {
		end++
	}
	addr, err := netip.ParseAddr(src[pos:end])
	if err != nil {
		return addressLiteral{}, false
	}
	literal := addressLiteral{kind: TokenIPv6, end: end}
	if addr.Is4() {
		literal.kind = TokenIPv4
	}
	length, lengthEnd, ok := scanPrefixLength(src, end)
	if !ok {
		return literal, true
	}
	literal = addressLiteral{kind: TokenPrefix, end: lengthEnd}
	if !fitsAddress(length, addr) {
		literal.problem = "lex error: invalid prefix length " + length
	}
	bounds, rangeEnd, ok := scanPrefixRange(src, lengthEnd)
	if !ok {
		return literal, true
	}
	literal.kind, literal.end = TokenPrefixRange, rangeEnd
	if literal.problem == "" && bounds != nil && !bounds.fit(addr) {
		literal.problem = fmt.Sprintf("lex error: invalid prefix pattern range: {%s, %s}", bounds.low, bounds.high)
	}
	return literal, true
}

func fitsAddress(digits string, addr netip.Addr) bool {
	value, err := strconv.Atoi(digits)
	// The only possible error for a digit run is overflow, which is out of range too.
	return err == nil && value <= addr.BitLen()
}

type prefixBounds struct{ low, high string }

func (b prefixBounds) fit(addr netip.Addr) bool {
	low, lowErr := strconv.Atoi(b.low)
	high, highErr := strconv.Atoi(b.high)
	return lowErr == nil && highErr == nil && low <= high && high <= addr.BitLen()
}

func scanPrefixLength(src string, from int) (string, int, bool) {
	i := skipPrefixTrivia(src, from)
	if i >= len(src) || src[i] != '/' {
		return "", 0, false
	}
	return scanDigits(src, skipPrefixTrivia(src, i+1))
}

// scanPrefixRange returns nil bounds for "+" and "-". Those count only in front of
// a set separator, so address arithmetic keeps its operator.
func scanPrefixRange(src string, from int) (*prefixBounds, int, bool) {
	i := skipPrefixTrivia(src, from)
	if i >= len(src) {
		return nil, 0, false
	}
	switch src[i] {
	case '+', '-':
		after := skipPrefixTrivia(src, i+1)
		ok := after < len(src) && (src[after] == ',' || src[after] == ']')
		return nil, i + 1, ok
	case '{':
		return scanPrefixBounds(src, i+1)
	}
	return nil, 0, false
}

// BIRD requires both numbers, so "{24}" is not a range and its brace opens a block.
func scanPrefixBounds(src string, from int) (*prefixBounds, int, bool) {
	low, i, ok := scanDigits(src, skipPrefixTrivia(src, from))
	if !ok {
		return nil, 0, false
	}
	i = skipPrefixTrivia(src, i)
	if i >= len(src) || src[i] != ',' {
		return nil, 0, false
	}
	high, i, ok := scanDigits(src, skipPrefixTrivia(src, i+1))
	if !ok {
		return nil, 0, false
	}
	i = skipPrefixTrivia(src, i)
	if i >= len(src) || src[i] != '}' {
		return nil, 0, false
	}
	return &prefixBounds{low: low, high: high}, i + 1, true
}

func scanDigits(src string, from int) (string, int, bool) {
	i := from
	for i < len(src) && isDigit(src[i]) {
		i++
	}
	return src[from:i], i, i > from
}

// An unterminated or nested comment is not skipped, so the trivia scanner still
// reaches it and reports it.
func skipPrefixTrivia(src string, from int) int {
	i := from
	for i < len(src) {
		switch {
		case isSpaceByte(src[i]):
			i++
		case src[i] == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			body := src[i+2:]
			closing := strings.Index(body, "*/")
			if closing < 0 || strings.Contains(body[:closing+1], "/*") {
				return i
			}
			i += 2 + closing + 2
		default:
			return i
		}
	}
	return i
}

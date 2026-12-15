package birdc

// Raw byte captures from a live BIRD 2.17.1 control socket, taken with a raw
// unix-socket probe so the exact wire framing (code/dash/space) is preserved
// verbatim — birdc itself strips this before printing, so these were captured
// below that layer.
//
// Addresses and AS numbers have been rewritten to the documentation ranges of
// RFC 5398 (AS64496, AS65551) and RFC 5737 / RFC 3849 (192.0.2.0/24,
// 198.51.100.0/24, 203.0.113.0/24, 2001:db8::/32). The framing is untouched.

const fixtureBanner = "0001 BIRD 2.17.1 ready.\n"

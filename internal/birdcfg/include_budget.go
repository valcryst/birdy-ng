package birdcfg

import "fmt"

// Without a bound a few small files that include each other several times expand
// exponentially, in the loader's tree as well as in a candidate's text.
const (
	maxIncludeReads   = 10_000
	maxExpandedSource = 64 << 20
)

// includeSize is what BIRD reads for a file with everything it includes.
type includeSize struct {
	reads int
	bytes int
}

// includeBudget caps the expanded size of one config and stays exhausted once exceeded.
type includeBudget struct {
	used      includeSize
	exhausted bool
}

func (b *includeBudget) take(size includeSize) bool {
	if b.exhausted || size.reads > maxIncludeReads-b.used.reads || size.bytes > maxExpandedSource-b.used.bytes {
		b.exhausted = true
		return false
	}
	b.used.reads += size.reads
	b.used.bytes += size.bytes
	return true
}

func includeBudgetMessage() string {
	return fmt.Sprintf("include error: the config expands to more than %d file reads or %d MiB; include large or nested files less often",
		maxIncludeReads, maxExpandedSource>>20)
}

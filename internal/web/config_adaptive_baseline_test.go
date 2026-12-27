package web

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/store"
)

// AdaptiveConfigBaseline uses the same canonical paths as readAdaptiveConfig so adoption fixtures compare equal.
func AdaptiveConfigBaseline(root, configDir, entry string) (store.ConfigBaseline, error) {
	entry = filepath.Clean(entry)
	parsed := birdcfg.ParseConfigTree(root, entry)
	if len(parsed.Diagnostics) != 0 {
		return store.ConfigBaseline{}, fmt.Errorf("parse %s: %s", entry, parsed.Diagnostics[0].String())
	}
	candidate, err := buildAdaptiveCandidate(parsed, filepath.Clean(configDir), nil)
	if err != nil {
		return store.ConfigBaseline{}, err
	}
	baseline := adaptiveBaselineFromFiles(candidate.set.Files, candidate.parsed.Logical, root, parsedEntryPath(parsed, entry), false)
	if msg := baseline.Validate(); msg != "" {
		return store.ConfigBaseline{}, errors.New(msg)
	}
	return baseline, nil
}

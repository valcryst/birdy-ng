//go:build integration

package render

import (
	"testing"
)

func policyFilter(t *testing.T, filters []PolicyFilter, family string) PolicyFilter {
	t.Helper()
	for _, f := range filters {
		if f.Family == family {
			return f
		}
	}
	t.Fatalf("no %s filter in %+v", family, filters)
	return PolicyFilter{}
}

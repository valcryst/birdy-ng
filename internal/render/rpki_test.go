//go:build integration

package render

import (
	"github.com/valcryst/birdy-ng/internal/store"
)

func rtr() store.RPKIServer {
	return store.RPKIServer{
		ID: 1, Name: "cloudflare", Description: "Public RTR",
		Host: "rtr.rpki.cloudflare.com", Port: 8282, Enabled: true,
		Refresh: 900, Retry: 90, Expire: 172800,
	}
}

func rovPolicy(mode string) store.Policy {
	p := sanityPolicy()
	p.ROV = mode
	return p
}

package federation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchAdaptiveModelPreservesRefusalsAndLegacyStatus(t *testing.T) {
	const hostile = "target-only-marker"
	const configUnreadable = "The target cannot read its config files; review them on the target."
	for _, tc := range []struct {
		name       string
		handler    http.HandlerFunc
		notOffered bool
		want       string
		refusal    *RemoteRefusal
	}{
		{
			name: "login redirect is not offered",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			},
			notOffered: true,
			want:       "does not offer this read-only view",
		},
		{
			name:       "unknown path is not offered",
			handler:    http.NotFound,
			notOffered: true,
			want:       "does not offer this read-only view",
		},
		{
			name: "html page is not offered",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html>"+hostile+"</html>")
			},
			notOffered: true,
			want:       "does not offer this read-only view",
		},
		{
			name: "rejected token keeps the fixed sentence",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, hostile)
			},
			want: "the remote Birdy rejected the instance token (HTTP 401)",
		},
		{
			name: "structured refusal is kept",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				fmt.Fprintf(w, `{"error":%q}`, configUnreadable)
			},
			want:    configUnreadable,
			refusal: &RemoteRefusal{Status: http.StatusConflict, Message: configUnreadable},
		},
		{
			name: "server error quotes neither body nor URL",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, "<html>"+hostile+"</html>")
			},
			want: "remote Birdy returned HTTP 500",
		},
		{
			name: "over the limit keeps the adaptive model sentence",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `"`+strings.Repeat("x", 4<<20)+`"`)
			},
			want: "remote adaptive model policies exceeds 4096 KiB",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			_, err := (Client{BaseURL: srv.URL + "/hidden", Token: "secret", HTTP: loopbackClient}).
				FetchAdaptiveModel(context.Background(), "policies")
			if err == nil {
				t.Fatal("want an error")
			}
			if errors.Is(err, ErrNotOffered) != tc.notOffered {
				t.Errorf("ErrNotOffered = %v, want %v", errors.Is(err, ErrNotOffered), tc.notOffered)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), hostile) || strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), "http://") {
				t.Errorf("error quotes target detail: %v", err)
			}
			if tc.refusal != nil {
				var refusal *RemoteRefusal
				if !errors.As(err, &refusal) || refusal.Status != tc.refusal.Status || refusal.Message != tc.refusal.Message {
					t.Errorf("refusal = %+v, want %+v", refusal, tc.refusal)
				}
			}
		})
	}
}

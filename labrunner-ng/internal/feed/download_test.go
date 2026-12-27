package feed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDownloadContinuesAndVerifies(t *testing.T) {
	content := bytes.Repeat([]byte("route"), 1000)
	var ranges []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}))
	defer server.Close()
	sum := sha256.Sum256(content)
	good := Source{server.URL + "/bview.gz", hex.EncodeToString(sum[:])}
	quiet := func(string) {}

	// Nothing yet, interrupted, and complete but not renamed.
	for _, have := range []int{0, 1234, len(content)} {
		target := filepath.Join(t.TempDir(), "dumps", good.Name())
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target+".partial", content[:have], 0o600); err != nil {
			t.Fatal(err)
		}
		if err := good.Download(context.Background(), target, quiet); err != nil {
			t.Fatalf("with %d bytes: %v", have, err)
		}
		if got, _ := os.ReadFile(target); !bytes.Equal(got, content) {
			t.Errorf("with %d bytes: got %d bytes", have, len(got))
		}
	}
	if ranges[0] != "" || ranges[1] != "bytes=1234-" {
		t.Errorf("got %q", ranges)
	}

	target := filepath.Join(t.TempDir(), "x")
	if err := (Source{good.URL, "00"}).Download(context.Background(), target, quiet); err == nil {
		t.Error("a wrong checksum was accepted")
	}
	for _, name := range []string{target, target + ".partial"} {
		if _, err := os.Stat(name); err == nil {
			t.Errorf("%s is left", name)
		}
	}
}

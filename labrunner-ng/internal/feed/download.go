package feed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
)

type Source struct{ URL, SHA256 string }

// Default is a fixed dump and not the latest one: networks leave the collector,
// and a lab whose neighbor is missing in the dump cannot be built. RIPE keeps
// the files for good.
var Default = Source{
	URL:    "https://data.ris.ripe.net/rrc12/2026.12/bview.20261222.0800.gz",
	SHA256: "629ef9571e7d1ac8e695008251c693e82a9b08c23372aaac9697b4520efdf8eb",
}

func (s Source) Name() string { return path.Base(s.URL) }

// Download stores the dump as target. An interrupted download continues where
// it stopped, target only exists once it is complete and verified.
func (s Source) Download(ctx context.Context, target string, log func(string)) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	partial := target + ".partial"
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := s.fetch(ctx, f, log); err != nil {
		return fmt.Errorf("download of %s: %w", s.URL, err)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != s.SHA256 {
		// Continuing would never repair it.
		return errors.Join(fmt.Errorf("download of %s: wrong checksum, try again", s.URL), f.Close(), os.Remove(partial))
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(partial, target)
}

func (s Source) fetch(ctx context.Context, f *os.File, log func(string)) error {
	have, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "labrunner-ng")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		return nil // already complete, the checksum decides
	case http.StatusOK:
		have = 0
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	default:
		return errors.New(res.Status)
	}
	p := &progress{done: have, total: have + res.ContentLength, log: log}
	_, err = io.Copy(io.MultiWriter(f, p), res.Body)
	return err
}

type progress struct {
	done, total, tenth int64
	log                func(string)
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.total > 0 {
		if tenth := p.done * 10 / p.total; tenth > p.tenth {
			p.tenth = tenth
			p.log(fmt.Sprintf("%d%% of %d MB", tenth*10, p.total/1_000_000))
		}
	}
	return len(b), nil
}

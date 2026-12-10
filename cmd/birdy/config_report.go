package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/valcryst/birdy-ng/internal/render"
)

// configReport keeps the first write error so callers can finish formatting a
// report without losing either the output failure or the command's verdict.
type configReport struct {
	out io.Writer
	err error
}

func (r *configReport) printf(format string, args ...any) {
	if r.err == nil {
		_, r.err = fmt.Fprintf(r.out, format, args...)
	}
}

func (r *configReport) println(text string) {
	r.printf("%s\n", text)
}

func (r *configReport) result(command string, err error) error {
	if r.err == nil {
		return err
	}
	outputErr := fmt.Errorf("%s: write report: %w", command, r.err)
	if err == nil {
		return outputErr
	}
	return errors.Join(err, outputErr)
}

func (r *configReport) writeDiffHunks(hunks []render.Hunk) {
	for _, hunk := range hunks {
		r.println(hunk.Header())
		for _, line := range hunk.Lines {
			r.printf("%c%s\n", line.Op, line.Text)
		}
	}
}

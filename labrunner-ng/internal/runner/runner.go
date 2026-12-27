// Package runner executes the steps of an action and reports them as events.
package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

type EventKind string

const (
	StepStarted  EventKind = "step_started"
	StepOutput   EventKind = "step_output"
	StepFinished EventKind = "step_finished"
)

type Event struct {
	Kind    EventKind     `json:"kind"`
	Index   int           `json:"index"`
	Total   int           `json:"total"`
	Name    string        `json:"name"`
	Text    string        `json:"text,omitempty"`
	Elapsed time.Duration `json:"elapsed,omitempty"`
	Err     error         `json:"-"`
}

// Step runs either a prepared command or Func.
type Step struct {
	Name    string
	Command engine.Command
	Func    func(ctx context.Context, log func(string)) error
}

type Options struct {
	// Attach hands the terminal to the commands: colors, progress bars and
	// password prompts work, but no output events are sent.
	Attach bool
}

const stopGrace = 10 * time.Second

// Run executes steps in order and stops at the first failure. emit is never
// called concurrently.
func Run(ctx context.Context, steps []Step, opts Options, emit func(Event)) error {
	for i, step := range steps {
		ev := Event{Index: i + 1, Total: len(steps), Name: step.Name}
		started := ev
		started.Kind, started.Text = StepStarted, step.Command.Display
		emit(started)

		log := func(line string) {
			out := ev
			out.Kind, out.Text = StepOutput, line
			emit(out)
		}
		begin := time.Now()
		var err error
		if step.Func != nil {
			err = step.Func(ctx, log)
		} else {
			err = runCommand(ctx, step.Command, opts, log)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		done := ev
		done.Kind, done.Elapsed, done.Err = StepFinished, time.Since(begin), err
		emit(done)
		if err != nil {
			return fmt.Errorf("%s: %w", step.Name, err)
		}
	}
	return nil
}

func runCommand(ctx context.Context, c engine.Command, opts Options, log func(string)) error {
	cmd := exec.CommandContext(ctx, c.Args[0], c.Args[1:]...)
	cmd.Dir, cmd.Env = c.Dir, c.Env
	cmd.WaitDelay = stopGrace
	if opts.Attach {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		// Ctrl+C already reached the child through the terminal. A second
		// signal makes Compose abort instead of shutting down cleanly.
		cmd.Cancel = func() error { return nil }
		return cmd.Run()
	}
	w := &lineWriter{log: log}
	cmd.Stdout, cmd.Stderr = w, w
	isolate(cmd)
	err := cmd.Run()
	w.flush()
	if ctx.Err() != nil {
		killGroup(cmd)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command itself succeeded, a background child kept the pipe open.
		err = nil
	}
	return err
}

// lineWriter also splits at \r so that progress output does not pile up in
// one endless line.
type lineWriter struct {
	mu  sync.Mutex
	buf strings.Builder
	log func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range p {
		if b == '\n' || b == '\r' {
			w.emit()
			continue
		}
		w.buf.WriteByte(b)
	}
	return len(p), nil
}

func (w *lineWriter) emit() {
	if w.buf.Len() > 0 {
		w.log(w.buf.String())
		w.buf.Reset()
	}
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.emit()
}

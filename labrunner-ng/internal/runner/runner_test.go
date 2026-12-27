//go:build unix

package runner

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

func shell(script string) Step {
	return Step{Name: "sh", Command: engine.Command{Args: []string{"sh", "-c", script}, Dir: os.TempDir(), Env: os.Environ()}}
}

func TestRunStreamsLinesAndStopsAtFailure(t *testing.T) {
	var lines []string
	finished := 0
	err := Run(context.Background(), []Step{shell(`printf 'a\rb\n'; echo c >&2; printf d`), shell("exit 3"), shell("echo never")}, Options{}, func(ev Event) {
		switch ev.Kind {
		case StepOutput:
			lines = append(lines, ev.Text)
		case StepFinished:
			finished++
		}
	})
	if err == nil || finished != 2 {
		t.Errorf("err %v, finished %d", err, finished)
	}
	if !slices.Equal(lines, []string{"a", "b", "c", "d"}) {
		t.Errorf("got %q", lines)
	}
}

func TestCancelReachesChildren(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	begin := time.Now()
	err := Run(ctx, []Step{shell("sleep 60 & echo up; wait")}, Options{}, func(ev Event) {
		if ev.Kind == StepOutput {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || time.Since(begin) > 5*time.Second {
		t.Errorf("err %v after %s", err, time.Since(begin))
	}
}

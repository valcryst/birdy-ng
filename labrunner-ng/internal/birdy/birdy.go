// Package birdy provides the Birdy-ng binary that lab images are built with.
package birdy

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/runner"
)

const imageBinary = "/usr/local/bin/birdy"

// ErrNotConfigured lets frontends offer the setting instead of a dead end.
var ErrNotConfigured = errors.New("no Birdy-ng configured, set a source folder or a binary with 'labrunner-ng birdy'")

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

// Check reports whether b can be used, without starting anything.
func Check(b config.Birdy) error {
	switch b.Mode {
	case config.BirdySource:
		if b.Source == "" {
			return errors.New("birdy.source is not set")
		}
		for _, p := range []string{"go.mod", "cmd/birdy"} {
			if _, err := os.Stat(filepath.Join(b.Source, p)); err != nil {
				return fmt.Errorf("%s is not a Birdy-ng source folder: %s is missing", b.Source, p)
			}
		}
		if _, err := exec.LookPath("go"); err != nil {
			return errors.New("building Birdy-ng from source needs Go on this machine, use a binary instead")
		}
		return nil
	case config.BirdyBinary:
		if b.Binary == "" {
			return errors.New("birdy.binary is not set")
		}
		_, err := binaryMachine(b.Binary)
		return err
	case config.BirdyImage:
		if b.Image == "" {
			return errors.New("birdy.image is not set")
		}
		return nil
	}
	return ErrNotConfigured
}

// Step places the binary at the lab's stage path, built or checked for the
// architecture of the daemon that builds the image.
func Step(t *engine.Target) (runner.Step, error) {
	if err := Check(t.Birdy); err != nil {
		return runner.Step{}, err
	}
	dest := filepath.Join(t.Root, filepath.FromSlash(t.Birdy.Stage))
	return runner.Step{Name: "birdy", Func: func(ctx context.Context, log func(string)) error {
		arch, err := t.Arch(ctx)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		// Never leave the binary of an earlier run behind if this one fails.
		if err := os.RemoveAll(dest); err != nil {
			return err
		}
		switch t.Birdy.Mode {
		case config.BirdySource:
			log(fmt.Sprintf("Building Birdy-ng for linux/%s from %s", arch, t.Birdy.Source))
			return build(ctx, t.Birdy.Source, dest, arch)
		case config.BirdyBinary:
			log("Using Birdy-ng binary " + t.Birdy.Binary)
			if err := checkArch(t.Birdy.Binary, arch); err != nil {
				return err
			}
			return copyFile(t.Birdy.Binary, dest)
		default:
			log("Extracting Birdy-ng from image " + t.Birdy.Image)
			return extract(ctx, t, dest)
		}
	}}, nil
}

func build(ctx context.Context, source, dest, arch string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", dest, "./cmd/birdy")
	cmd.Dir = source
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %w\n%s", err, out)
	}
	return nil
}

func extract(ctx context.Context, t *engine.Target, dest string) error {
	id, err := t.Output(ctx, "create", "--pull", "missing", t.Birdy.Image)
	if err != nil {
		return err
	}
	defer func() { _, _ = t.Output(context.WithoutCancel(ctx), "rm", id) }()
	_, err = t.Output(ctx, "cp", id+":"+imageBinary, dest)
	return err
}

func binaryMachine(path string) (elf.Machine, error) {
	f, err := elf.Open(path)
	if err != nil {
		var format *elf.FormatError
		if errors.As(err, &format) || errors.Is(err, io.EOF) {
			return 0, fmt.Errorf("%s is not a Linux binary", path)
		}
		return 0, err
	}
	defer f.Close()
	return f.Machine, nil
}

func checkArch(path, arch string) error {
	machine, err := binaryMachine(path)
	if err != nil {
		return err
	}
	if want, ok := machines[arch]; ok && machine != want {
		return fmt.Errorf("%s is built for %s, the engine runs on %s", path, machine, arch)
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

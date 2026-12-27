// Package browser opens addresses in the user's web browser.
package browser

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// ErrNone means that this session has no way to show a browser, for example
// over SSH.
var ErrNone = errors.New("no browser available in this session")

func command() (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		return "open", nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler"}
	}
	// Without a display xdg-open may start a text browser inside the TUI.
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return "", nil
	}
	return "xdg-open", nil
}

// Open returns once the browser has been asked. It does not wait for it to end.
func Open(url string) error {
	name, args := command()
	if name == "" {
		return ErrNone
	}
	cmd := exec.Command(name, append(args, url)...)
	if err := cmd.Start(); err != nil {
		return errors.Join(ErrNone, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

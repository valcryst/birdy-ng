// Package editor finds the user's text editor.
package editor

import (
	"os"
	"os/exec"
	"strings"
)

// Command returns the editor with its arguments, or nil if there is none.
func Command() []string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := strings.Fields(os.Getenv(name)); len(v) > 0 {
			return v
		}
	}
	for _, name := range []string{"nano", "vim", "vi"} {
		if _, err := exec.LookPath(name); err == nil {
			return []string{name}
		}
	}
	return nil
}

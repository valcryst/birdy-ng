package labs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncUpdatesOnlyUntouchedFiles(t *testing.T) {
	dir := t.TempDir()
	file := func(s string) []byte { return []byte(s) }
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return string(data)
	}
	first := map[string][]byte{"same": file("1"), "edited": file("1"), "gone": file("1")}
	if _, err := Sync(first, dir, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "edited"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	second := map[string][]byte{"same": file("2"), "edited": file("2")}
	// Twice: a kept file must not count as untouched once the manifest is rewritten.
	for range 2 {
		kept, err := Sync(second, dir, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(kept) != 1 || read("edited") != "mine" || read("same") != "2" || read("gone") != "" {
			t.Fatalf("kept %v, edited %q, same %q, gone %q", kept, read("edited"), read("same"), read("gone"))
		}
	}
	if _, err := Sync(second, dir, true); err != nil {
		t.Fatal(err)
	}
	if read("edited") != "2" || read("edited.bak") != "mine" {
		t.Error("overwrite must replace the file and keep a backup")
	}
}

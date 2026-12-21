package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Replace(path, []byte("new"), 0444); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("read %q: %v", got, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0444 {
		t.Fatalf("mode: %v, %v", st, err)
	}
	target := filepath.Join(dir, "subdir")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Replace(target, nil, 0600); err == nil {
		t.Fatal("replaced directory")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("temporary file leaked: %v, %v", files, err)
	}
}

package config

import (
	"errors"
	"os"
	"testing"
)

func TestSaveMountedSettingsLockedByAnotherOpenFile(t *testing.T) {
	editor := newTestEditor(t, "# original\n", Options{})
	path := editor.active.FilePath
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := lockMountedSettings(file); err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	original := readEditorFile(t, editor)
	if err := saveMountedSettings(path, info, original, []byte("# replacement\n"), 0o600); !errors.Is(err, ErrLocked) {
		t.Fatalf("concurrent save returned %v", err)
	}
	if string(readEditorFile(t, editor)) != string(original) {
		t.Fatal("concurrent save modified the locked file")
	}
}

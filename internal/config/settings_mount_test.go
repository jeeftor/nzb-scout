package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestFileMountPointRequiresExactPath(t *testing.T) {
	mounts := `1 0 0:26 / / rw - overlay overlay rw
2 1 8:2 /configsource /config rw shared:2 - ext4 /dev/example rw
3 2 8:2 /source.yaml /config/mounted\040config.yaml rw - ext4 /dev/example rw
4 2 8:2 /source.yaml /config/escaped\011tab\012newline\134040.yaml rw - ext4 /dev/example rw
5 2 8:2 /source.yaml /config/unicode space.yaml rw - ext4 /dev/example rw
invalid line`
	for _, check := range []struct {
		path string
		want bool
	}{
		{"/config/config.yaml", false},
		{"/source.yaml", false},
		{"/config/mounted config.yaml", true},
		{"/config/escaped\ttab\nnewline\\040.yaml", true},
		{"/config/unicode\u00a0space.yaml", true},
		{"/config/mounted config.yaml.backup", false},
	} {
		if got := hasMountPoint(strings.NewReader(mounts), check.path); got != check.want {
			t.Errorf("Mount point at %q = %t, want %t", check.path, got, check.want)
		}
	}
}

func TestSaveMountedSettingsGrowsAndTruncatesSameFile(t *testing.T) {
	editor := newTestEditor(t, "search:\n  concurrency: 1\n", Options{})
	path := editor.active.FilePath
	open, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	snapshot, err := open.Stat()
	if err != nil {
		t.Fatal(err)
	}
	original := readEditorFile(t, editor)
	for _, check := range []struct {
		candidate string
		want      int
	}{
		{"# new comment with a longer configuration\nsearch:\n  concurrency: 20\n", 20},
		{"search:\n  concurrency: 2\n", 2},
	} {
		if err := saveMountedSettings(path, snapshot, original, []byte(check.candidate), 0o600); err != nil {
			t.Fatal(err)
		}
		current, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(snapshot, current) || !mountedSettingsEqual(open, []byte(check.candidate)) {
			t.Fatal("save did not replace the exact bytes on the original inode")
		}
		cfg, err := Load(editor.options)
		if err != nil || cfg.Search.Concurrency != check.want {
			t.Fatalf("saved file did not parse as the new configuration: %v", err)
		}
		original = []byte(check.candidate)
	}
}

func TestSaveMountedSettingsRejectsOnDiskChanges(t *testing.T) {
	for _, change := range []string{"content", "mode", "inode", "symlink"} {
		t.Run(change, func(t *testing.T) {
			editor := newTestEditor(t, "search:\n  concurrency: 1\n", Options{})
			path := editor.active.FilePath
			original := readEditorFile(t, editor)
			snapshot, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "content":
				if err := os.WriteFile(path, []byte("search:\n  concurrency: 2\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(path, 0o640); err != nil {
					t.Fatal(err)
				}
			case "inode", "symlink":
				moved := path + ".moved"
				if err := os.Rename(path, moved); err != nil {
					t.Fatal(err)
				}
				if change == "symlink" {
					err = os.Symlink(moved, path)
				} else {
					err = os.WriteFile(path, original, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			want := string(readEditorFile(t, editor))
			if err := saveMountedSettings(path, snapshot, original, []byte("search:\n  concurrency: 3\n"), 0o600); !errors.Is(err, errConfigChanged) {
				t.Fatalf("save did not refuse the changed file: %v", err)
			}
			if got := string(readEditorFile(t, editor)); got != want {
				t.Fatal("rejected save changed the current config")
			}
		})
	}
}

func TestMountedSettingsCredentialPermissionsAndRestore(t *testing.T) {
	editor := newTestEditor(t, "# existing config\n", Options{})
	path := editor.active.FilePath
	original := readEditorFile(t, editor)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveMountedSettings(path, snapshot, original, []byte("sabnzbd:\n  api_key: fixture-replacement\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	changed, err := file.Stat()
	if err != nil || changed.Mode().Perm() != 0o600 {
		t.Fatal("mounted credential write left group or other access")
	}
	if err := restoreMountedSettings(file, original, snapshot.Mode()); err != nil {
		t.Fatal(err)
	}
	if err := verifyMountedSettings(file, path, snapshot, original, snapshot.Mode()); err != nil {
		t.Fatalf("rollback did not restore the file and mode: %v", err)
	}
}

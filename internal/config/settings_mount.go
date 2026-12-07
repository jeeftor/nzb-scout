package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var errConfigChanged = fmt.Errorf("%w: the config file changed while saving. Reload Settings and try again.", ErrLocked)

var mountPathUnescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// Only a mount on the file itself requires keeping the inode. Directory mounts
// and unverifiable mount information retain the regular atomic save path.
func isFileMount(path string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return false
	}
	mounts, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	defer mounts.Close()
	return hasMountPoint(mounts, resolved)
}

func hasMountPoint(mounts io.Reader, path string) bool {
	lines := bufio.NewReader(mounts)
	for {
		line, err := lines.ReadString('\n')
		// proc_pid_mountinfo puts the escaped mount point in field five.
		fields := strings.SplitN(line, " ", 6)
		if len(fields) == 6 && mountPathUnescape.Replace(fields[4]) == path {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func saveMountedSettings(path string, info fs.FileInfo, original, output []byte, mode fs.FileMode) (err error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := lockMountedSettings(file); err != nil {
		return err
	}
	if err := verifyMountedSettings(file, path, info, original, info.Mode()); err != nil {
		return err
	}
	expectedMode := info.Mode()
	if mode != info.Mode().Perm() {
		// Close group and other access before writing any replacement credential.
		if err := file.Chmod(mode); err != nil {
			return fmt.Errorf("restrict mounted config permissions: %w", err)
		}
		expectedMode = mode
	}
	if err := writeMountedSettings(file, output); err != nil {
		if restoreErr := restoreMountedSettings(file, original, info.Mode()); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restore mounted config: %w", restoreErr))
		}
		return err
	}
	// After a successful write and sync, a mismatch can be an external edit.
	// Report the conflict without overwriting those edits with the snapshot.
	return verifyMountedSettings(file, path, info, output, expectedMode)
}

func verifyMountedSettings(file *os.File, path string, original fs.FileInfo, expected []byte, mode fs.FileMode) error {
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(original, opened) || !os.SameFile(original, current) ||
		current.Mode() != mode || opened.Mode() != mode || !mountedSettingsEqual(file, expected) {
		return errConfigChanged
	}
	return nil
}

func mountedSettingsEqual(file *os.File, expected []byte) bool {
	data, err := io.ReadAll(io.NewSectionReader(file, 0, int64(len(expected))+1))
	return err == nil && bytes.Equal(data, expected)
}

func writeMountedSettings(file *os.File, data []byte) error {
	if written, err := file.WriteAt(data, 0); err != nil {
		return err
	} else if written != len(data) {
		return io.ErrShortWrite
	}
	if err := file.Truncate(int64(len(data))); err != nil {
		return err
	}
	return file.Sync()
}

func restoreMountedSettings(file *os.File, original []byte, mode fs.FileMode) error {
	if err := writeMountedSettings(file, original); err != nil {
		return err
	}
	// Broaden permissions only after confirming there are no replacement bytes left.
	if !mountedSettingsEqual(file, original) {
		return errConfigChanged
	}
	info, err := file.Stat()
	if err != nil || info.Mode() == mode {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	return file.Sync()
}

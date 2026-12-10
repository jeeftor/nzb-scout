package nzb

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Cache stores normalized NZBs by their byte hash.
type Cache struct {
	dir string
}

// OpenCache returns a cache rooted in the configured data directory.
func OpenCache(dataDir string) Cache {
	return Cache{dir: filepath.Join(dataDir, "nzb")}
}

// Read loads and verifies a cached NZB.
func (cache Cache) Read(sha string) ([]byte, error) {
	name, err := cache.filename(sha)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open cached NZB: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxSize+1))
	if err != nil {
		return nil, fmt.Errorf("read cached NZB: %w", err)
	}
	if len(data) > MaxSize || digest(data) != sha {
		return nil, errors.New("cached NZB does not match its hash or size limit")
	}
	return data, nil
}

// Put verifies data and atomically publishes it to the cache with private permissions.
func (cache Cache) Put(sha string, data []byte) error {
	name, err := cache.filename(sha)
	if err != nil {
		return err
	}
	if len(data) > MaxSize || digest(data) != sha {
		return errors.New("NZB does not match its cache hash or size limit")
	}
	if err := os.MkdirAll(cache.dir, 0o700); err != nil {
		return fmt.Errorf("create NZB cache directory: %w", err)
	}
	file, err := os.CreateTemp(cache.dir, ".nzb-*")
	if err != nil {
		return fmt.Errorf("create temporary NZB: %w", err)
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write cached NZB: %w", err)
	}
	if err := os.Rename(file.Name(), name); err != nil {
		return fmt.Errorf("publish cached NZB: %w", err)
	}
	return nil
}

// Remove deletes a cached NZB and succeeds if it is already absent.
func (cache Cache) Remove(sha string) error {
	name, err := cache.filename(sha)
	if err != nil {
		return err
	}
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove cached NZB: %w", err)
	}
	return nil
}

// RemoveOrphans deletes aged, unreferenced NZBs while the caller excludes cache writers.
func (cache Cache) RemoveOrphans(ctx context.Context, referenced map[string]struct{}, before time.Time) error {
	entries, err := os.ReadDir(cache.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list cached NZBs: %w", err)
	}
	var cleanupErr error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return errors.Join(cleanupErr, err)
		}
		sha, ok := strings.CutSuffix(entry.Name(), ".nzb")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		if _, ok := referenced[sha]; ok {
			continue
		}
		if _, err := cache.filename(sha); err != nil {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("inspect cached NZB: %w", err))
			continue
		}
		if info.Mode().IsRegular() && info.ModTime().Before(before) {
			cleanupErr = errors.Join(cleanupErr, cache.Remove(sha))
		}
	}
	return cleanupErr
}

func (cache Cache) filename(sha string) (string, error) {
	if len(sha) != 64 || strings.ToLower(sha) != sha {
		return "", errors.New("invalid NZB cache hash")
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return "", errors.New("invalid NZB cache hash")
	}
	return filepath.Join(cache.dir, sha+".nzb"), nil
}

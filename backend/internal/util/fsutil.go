package util

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// WriteFileAtomic writes data to a temporary file inside dir and atomically
// renames it to filepath.Join(dir, filename).
func WriteFileAtomic(dir, filename, tempPattern string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, filename)); err != nil {
		cleanup()
		return err
	}
	return nil
}

// PruneDirLRU removes the oldest matching files in dir until both file count
// and total byte size are within maxFiles and maxBytes. Callers sharing a
// directory across goroutines should guard calls with a mutex.
func PruneDirLRU(dir string, maxFiles int, maxBytes int64, include func(os.DirEntry) bool) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	for _, ent := range entries {
		if ent.IsDir() || (include != nil && !include(ent)) {
			continue
		}
		info, ierr := ent.Info()
		if ierr != nil {
			continue
		}
		items = append(items, item{
			path: filepath.Join(dir, ent.Name()),
			size: info.Size(),
			mod:  info.ModTime(),
		})
		total += info.Size()
	}
	remaining := len(items)
	if remaining <= maxFiles && total <= maxBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items {
		if remaining <= maxFiles && total <= maxBytes {
			break
		}
		if rerr := os.Remove(it.path); rerr == nil || errors.Is(rerr, os.ErrNotExist) {
			total -= it.size
			remaining--
		}
	}
}

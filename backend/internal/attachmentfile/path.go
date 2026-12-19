package attachmentfile

import (
	"fmt"
	"path/filepath"
	"strings"
)

func StoragePath(dir, storageName string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", fmt.Errorf("attachment storage directory not configured")
	}
	name, err := SafeStorageName(storageName)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func SafeStorageName(storageName string) (string, error) {
	name := strings.TrimSpace(storageName)
	if name == "" || name == "." || name == ".." || filepath.IsAbs(name) ||
		filepath.Base(name) != name || strings.ContainsAny(name, `/\:`) || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("invalid internal storage name")
	}
	return name, nil
}

func IsSafeStorageName(storageName string) bool {
	_, err := SafeStorageName(storageName)
	return err == nil
}

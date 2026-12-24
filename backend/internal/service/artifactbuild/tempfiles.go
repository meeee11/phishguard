package artifactbuild

import "os"

func mkTempDir(prefix string) (string, error)      { return os.MkdirTemp("", prefix) }
func writeTempFile(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }
func removeTempDir(dir string)                     { _ = os.RemoveAll(dir) }

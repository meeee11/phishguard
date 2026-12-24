package crypto

import (
	"sync"
	"testing"
)

func TestBeaconKeyringRotateConsistentAcrossReload(t *testing.T) {
	dir := t.TempDir()
	kr, err := EnsureBeaconKeyring(dir)
	if err != nil {
		t.Fatal(err)
	}
	initial, _ := kr.ActiveKey()
	if initial == "" {
		t.Fatal("missing initial active key")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := kr.RotateKey(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RotateKey error: %v", err)
	}
	activeMem, _ := kr.ActiveKey()
	reloaded, err := EnsureBeaconKeyring(dir)
	if err != nil {
		t.Fatal(err)
	}
	activeDisk, _ := reloaded.ActiveKey()
	if activeMem != activeDisk {
		t.Fatalf("in-memory active key %q disagrees with disk active key %q", activeMem, activeDisk)
	}
	if reloaded.GetPrivate(initial) == nil {
		t.Fatalf("retired initial key %q should remain available for decryption", initial)
	}
}

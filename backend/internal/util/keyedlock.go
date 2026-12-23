package util

import "sync"

// KeyedLock provides ref-counted per-key mutual exclusion without unbounded map growth.
type KeyedLock struct {
	mu    sync.Mutex
	locks map[string]*keyedLockEntry
}

type keyedLockEntry struct {
	mu   sync.Mutex
	refs int
}

// Lock acquires the mutex for key and returns an unlock function.
func (k *KeyedLock) Lock(key string) func() {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = make(map[string]*keyedLockEntry, 16)
	}
	ent := k.locks[key]
	if ent == nil {
		ent = &keyedLockEntry{}
		k.locks[key] = ent
	}
	ent.refs++
	k.mu.Unlock()

	ent.mu.Lock()
	return func() {
		ent.mu.Unlock()
		k.mu.Lock()
		ent.refs--
		if ent.refs <= 0 && k.locks[key] == ent {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

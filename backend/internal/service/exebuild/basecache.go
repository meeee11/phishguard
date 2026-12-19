package exebuild

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"sort"
	"sync"
)

const (
	baseCacheMax      = 32
	baseCacheMaxBytes = 48 << 20 // 48 MiB ceiling on cached compiled EXE binaries
)

type baseBuildEntry struct {
	key      string
	fallback bool
	data     []byte
	filename string
	kind     Kind
	slots    map[string]slotLoc
}

type baseInflight struct {
	done  chan struct{}
	entry *baseBuildEntry
	err   error
}

type baseCache struct {
	mu         sync.Mutex
	entries    map[string]*baseBuildEntry
	order      []string
	totalBytes int64
	inflight   map[string]*baseInflight
}

func newBaseCache() *baseCache {
	return &baseCache{
		entries:  make(map[string]*baseBuildEntry, baseCacheMax),
		order:    make([]string, 0, baseCacheMax),
		inflight: make(map[string]*baseInflight),
	}
}

func (c *baseCache) putLocked(e *baseBuildEntry) {
	if prev, exists := c.entries[e.key]; exists {
		c.totalBytes += int64(len(e.data)) - int64(len(prev.data))
		c.entries[e.key] = e
		c.touch(e.key)
		return
	}
	if int64(len(e.data)) > baseCacheMaxBytes {
		return
	}
	c.entries[e.key] = e
	c.totalBytes += int64(len(e.data))
	c.order = append(c.order, "")
	copy(c.order[1:], c.order[:len(c.order)-1])
	c.order[0] = e.key
	for len(c.order) > baseCacheMax || (c.totalBytes > baseCacheMaxBytes && len(c.order) > 1) {
		evict := c.order[len(c.order)-1]
		c.order[len(c.order)-1] = ""
		c.order = c.order[:len(c.order)-1]
		if old := c.entries[evict]; old != nil {
			c.totalBytes -= int64(len(old.data))
		}
		delete(c.entries, evict)
	}
}

func (c *baseCache) touch(key string) {
	for i, k := range c.order {
		if k == key {
			if i > 0 {
				copy(c.order[1:i+1], c.order[:i])
				c.order[0] = key
			}
			return
		}
	}
}

func (c *baseCache) getOrBuild(ctx context.Context, key string, buildFn func(context.Context) (*baseBuildEntry, error)) (*baseBuildEntry, error) {
	for {
		c.mu.Lock()
		if e, ok := c.entries[key]; ok {
			c.touch(key)
			c.mu.Unlock()
			return e, nil
		}
		if call, ok := c.inflight[key]; ok {
			c.mu.Unlock()
			select {
			case <-call.done:
				if call.err != nil && errors.Is(call.err, context.Canceled) && ctx.Err() == nil {
					continue
				}
				return call.entry, call.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		call := &baseInflight{done: make(chan struct{})}
		c.inflight[key] = call
		c.mu.Unlock()

		entry, err := func() (ent *baseBuildEntry, buildErr error) {
			defer func() {
				c.mu.Lock()
				if ent != nil && buildErr == nil {
					c.putLocked(ent)
				}
				delete(c.inflight, key)
				call.entry, call.err = ent, buildErr
				close(call.done)
				c.mu.Unlock()
			}()
			return buildFn(ctx)
		}()
		return entry, err
	}
}

func writeHashBytes(h hash.Hash, b []byte) {
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(b)))
	_, _ = h.Write(lenBuf[:])
	if len(b) > 0 {
		_, _ = h.Write(b)
	}
}

func writeHashStr(h hash.Hash, s string) { writeHashBytes(h, []byte(s)) }

func writeHashInt(h hash.Hash, v int) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(v))
	_, _ = h.Write(buf[:])
}

func (s *Service) baseCacheKey(resolved *resolvedBuild) string {
	h := sha256.New()
	for _, part := range []string{"basecache-v2", s.compilerKey, resolved.tmpl.Source, resolved.params.ServerIP} {
		writeHashStr(h, part)
	}
	writeHashInt(h, resolved.params.ServerPort)
	for _, part := range []string{resolved.params.OutputName, resolved.params.CallbackPubN, resolved.params.CallbackPubE} {
		writeHashStr(h, part)
	}
	var attIDs []string
	aligned := len(resolved.steps) == len(resolved.configs)
	for i, cfg := range resolved.configs {
		var shapes bool
		if aligned && resolved.steps[i] != nil && resolved.steps[i].Name() == cfg.Step {
			shapes = stepShapesBase(resolved.steps[i])
		} else {
			shapes = s.configShapesBase(cfg)
		}
		if !shapes {
			continue
		}
		writeHashStr(h, cfg.Step)
		writeHashBytes(h, cfg.Params)
		for _, id := range AttachmentIDsFromConfigs([]StepConfig{cfg}, s.registry.Get) {
			attIDs = appendUnique(attIDs, id)
		}
	}
	writeHashInt(h, len(attIDs))
	if len(attIDs) > 0 {
		sort.Strings(attIDs)
		for _, id := range attIDs {
			writeHashStr(h, id)
			if s.attachments != nil {
				if data, _, err := s.attachments(id); err == nil {
					sum := sha256.Sum256(data)
					writeHashBytes(h, sum[:])
					continue
				}
			}
			writeHashStr(h, "unresolved")
		}
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:])
}

func stepShapesBase(step Step) bool {
	if step == nil {
		return false
	}
	switch step.Stage() {
	case StagePrepare, StageRender, StageInject:
		return true
	}
	if StepPhase(step) == PhaseBase {
		return true
	}
	rp, ok := step.(RequiresProvider)
	return ok && len(rp.Requires()) > 0
}

func (s *Service) configShapesBase(cfg StepConfig) bool {
	def := s.registry.Get(cfg.Step)
	if def == nil {
		return false
	}
	step, err := def.New(cfg.Params)
	return err == nil && stepShapesBase(step)
}

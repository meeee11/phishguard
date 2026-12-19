package exebuild

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"time"

	domainexetools "fishtool/internal/domain/exetools"
	"fishtool/internal/logutil"
)

type slotLoc struct {
	spec    slotSpec
	marker  []byte
	offsets []int
}

func (s *Service) buildBaseEntry(ctx context.Context, resolved *resolvedBuild, key string) (*baseBuildEntry, error) {
	start := time.Now()
	slots := requiredSlots(resolved.tmpl.Source)
	if !slotGuard(resolved.tmpl.Source) {
		logutil.Warnf("exebuild: 模板直接使用身份占位符而未经过 beacon::slot_value(), 该配置回退为逐目标完整构建")
		return &baseBuildEntry{key: key, fallback: true}, nil
	}
	overrides := make(map[string]string, len(slots))
	for token, spec := range slots {
		overrides[token] = slotMarker(spec)
	}
	workDir, err := os.MkdirTemp("", "exebuild-base-*")
	if err != nil {
		return nil, &InputError{Stage: "config", Err: err}
	}
	defer os.RemoveAll(workDir)
	stepCtx := resolved.stepCtx
	stepCtx.WorkDir = workDir

	artifact, err := NewPipeline(s.compiler).buildWithOpts(ctx, resolved.tmpl, resolved.params, resolved.steps, stepCtx, buildOptions{
		varOverrides:     overrides,
		transformInclude: func(st Step) bool { return StepPhase(st) == PhaseBase },
	})
	if err != nil {
		s.recordAudit(ctx, domainexetools.BuildKindBase, nil, resolved.meta, err, time.Since(start).Milliseconds())
		return nil, err
	}

	entry := &baseBuildEntry{
		key: key, data: artifact.Data, filename: artifact.Filename, kind: artifact.Kind,
		slots: make(map[string]slotLoc, len(slots)),
	}
	for token, spec := range slots {
		marker := markerBytesFor(spec)
		offsets := findSlotOffsets(artifact.Data, string(marker))
		if len(offsets) == 0 {
			logutil.Warnf("exebuild: 编译产物中找不到身份槽 %s, 该配置回退为逐目标完整构建", token)
			entry.fallback, entry.slots = true, nil
			return entry, nil
		}
		entry.slots[token] = slotLoc{spec: spec, marker: marker, offsets: offsets}
	}

	throwawayID, err := generatePayloadID()
	if err != nil {
		return nil, fmt.Errorf("audit base build payload id: %w", err)
	}
	baseMeta := resolved.meta
	baseMeta.PayloadID = throwawayID
	baseMeta.SlotOffsets = slotOffsetMap(entry.slots)
	s.recordAudit(ctx, domainexetools.BuildKindBase, &artifact, baseMeta, nil, time.Since(start).Milliseconds())
	return entry, nil
}

func slotOffsetMap(slots map[string]slotLoc) map[string][]int {
	if len(slots) == 0 {
		return nil
	}
	out := make(map[string][]int, len(slots))
	for token, loc := range slots {
		out[token] = loc.offsets
	}
	return out
}

func verifyPatchedSlotBytes(data, marker []byte, offsets []int, value string) error {
	for _, off := range offsets {
		end := off + len(marker)
		if end > len(data) {
			return fmt.Errorf("slot at offset %d is beyond the artifact", off)
		}
		if string(data[off:off+len(value)]) != value {
			return fmt.Errorf("slot at offset %d does not carry the patched value", off)
		}
		for i := off + len(value); i < end; i++ {
			if data[i] != 0 {
				return fmt.Errorf("slot at offset %d has non-zero padding after the value", off)
			}
		}
	}
	return nil
}

func hasPhaseTargetStep(steps []Step) bool {
	for _, st := range steps {
		stage := st.Stage()
		if (stage == StageTransform || stage == StagePackage || stage == StageVerify) && StepPhase(st) == PhaseTarget {
			return true
		}
	}
	return false
}

func (s *Service) patchAndPackage(ctx context.Context, resolved *resolvedBuild, entry *baseBuildEntry, req BuildRequest) (*Artifact, error) {
	start := time.Now()
	payloadID := resolved.params.PayloadID
	label := resolved.params.TargetLabel
	if label == "" {
		label = "test"
	}
	if loc, ok := entry.slots["{{TARGET_LABEL}}"]; ok && len(label) >= loc.spec.size {
		return s.buildResolved(ctx, req, resolved)
	}

	data := bytes.Clone(entry.data)
	slotVals := [][3]string{
		{"{{PAYLOAD_ID}}", payloadID, "payload slot self-check"},
		{"{{TARGET_LABEL}}", label, "label slot self-check"},
	}
	for _, sv := range slotVals {
		if loc, ok := entry.slots[sv[0]]; ok {
			if err := patchSlotBytes(data, loc.marker, loc.offsets, sv[1]); err != nil {
				return nil, &InputError{Stage: "transform", Err: err}
			}
			if err := verifyPatchedSlotBytes(data, loc.marker, loc.offsets, sv[1]); err != nil {
				return nil, &InputError{Stage: "transform", Err: fmt.Errorf("%s: %w", sv[2], err)}
			}
		}
	}

	artifact := Artifact{
		Data: data, Filename: entry.filename, Kind: entry.kind,
		ContentType: entry.kind.ContentType(), Metadata: BuildMetadata{PayloadID: payloadID},
	}
	if hasPhaseTargetStep(resolved.steps) {
		workDir, err := os.MkdirTemp("", "exebuild-target-*")
		if err != nil {
			return nil, &InputError{Stage: "config", Err: err}
		}
		defer os.RemoveAll(workDir)
		stepCtx := resolved.stepCtx
		stepCtx.WorkDir = workDir
		artifact, err = NewPipeline(s.compiler).RunPhaseSteps(stepCtx, artifact, resolved.steps, func(st Step) bool {
			return StepPhase(st) == PhaseTarget
		})
		if err != nil {
			s.recordAudit(ctx, domainexetools.BuildKindPatch, nil, resolved.meta, err, time.Since(start).Milliseconds())
			return nil, err
		}
	}

	artifact.Metadata = mergeBuildMetadata(resolved.meta, artifact.Metadata)
	s.recordAudit(ctx, domainexetools.BuildKindPatch, &artifact, artifact.Metadata, nil, time.Since(start).Milliseconds())
	return &artifact, nil
}

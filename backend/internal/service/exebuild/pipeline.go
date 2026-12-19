package exebuild

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"

	"fishtool/internal/logutil"
)

type Pipeline struct{ compiler Compiler }

func NewPipeline(compiler Compiler) *Pipeline { return &Pipeline{compiler: compiler} }

type buildOptions struct {
	varOverrides     map[string]string
	transformInclude func(Step) bool
}

func (p *Pipeline) Build(ctx context.Context, template Template, params BuildParams, steps []Step, stepCtx StepContext) (*Artifact, error) {
	artifact, err := p.buildWithOpts(ctx, template, params, steps, stepCtx, buildOptions{})
	if err != nil {
		return nil, err
	}
	return &artifact, nil
}

func (p *Pipeline) buildWithOpts(ctx context.Context, template Template, params BuildParams, steps []Step, stepCtx StepContext, opts buildOptions) (Artifact, error) {
	if err := ValidateCompatibility(steps, template); err != nil {
		return Artifact{}, &InputError{Stage: "validate", Err: err}
	}
	SortSteps(steps)
	for _, s := range steps {
		if err := s.Validate(stepCtx); err != nil {
			if s.Required() {
				return Artifact{}, &InputError{Stage: "validate", Err: fmt.Errorf("step %q validation failed: %w", s.Name(), err)}
			}
			stepCtx.Logger.Warn("step validation warning", "step", s.Name(), "error", err)
		}
	}

	vars := baseTemplateVars(params)
	for _, s := range steps {
		for k, v := range s.TemplateVars(stepCtx) {
			vars[k] = v
		}
	}
	for k, v := range opts.varOverrides {
		vars[k] = v
	}
	source := SubstituteVars(template.Source, vars)

	var err error
	if source, err = InjectAll(source, steps, stepCtx); err != nil {
		return Artifact{}, &InputError{Stage: "inject", Err: fmt.Errorf("inject: %w", err)}
	}
	if errs, warns := FindResidualPlaceholders(source, enabledVars(vars), stepCtx.VarOwners); len(errs) > 0 {
		return Artifact{}, &InputError{Stage: "render", Err: fmt.Errorf("residual placeholder: %s", strings.Join(errs, "; "))}
	} else {
		for _, w := range warns {
			stepCtx.Logger.Warn(w)
		}
	}

	exeBytes, err := p.compiler.Compile(ctx, source)
	if err != nil {
		return Artifact{}, &InputError{Stage: "compile", Err: fmt.Errorf("compile: %w", err)}
	}
	outputName := params.OutputName
	if outputName == "" {
		outputName = DefaultOutputName
	}
	artifact := NewArtifact(exeBytes, outputName)
	artifact.Metadata.PayloadID = params.PayloadID

	artifact, _, skipped, err := runTransformSteps(stepCtx, artifact, steps, opts.transformInclude)
	if err != nil {
		return artifact, err
	}
	for _, entry := range skipped {
		artifact.Metadata.StepNames = appendUnique(artifact.Metadata.StepNames, entry)
	}
	return artifact, nil
}

func (p *Pipeline) RunPhaseSteps(stepCtx StepContext, artifact Artifact, steps []Step, include func(Step) bool) (Artifact, error) {
	SortSteps(steps)
	result, _, skipped, err := runTransformSteps(stepCtx, artifact, steps, include)
	for _, entry := range skipped {
		result.Metadata.StepNames = appendUnique(result.Metadata.StepNames, entry)
	}
	return result, err
}

func skippedStepEntry(step string, err error) string {
	msg := strings.TrimSpace(strings.ReplaceAll(err.Error(), "\n", " "))
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return fmt.Sprintf("%s (skipped: %s)", step, msg)
}

func runTransformSteps(stepCtx StepContext, artifact Artifact, steps []Step, include func(Step) bool) (Artifact, int, []string, error) {
	totalSteps := 0
	var skipped []string
	for _, s := range steps {
		st := s.Stage()
		if (st != StageTransform && st != StagePackage && st != StageVerify) || (include != nil && !include(s)) {
			continue
		}
		totalSteps++
		result, err := s.Transform(stepCtx, artifact)
		if err != nil {
			if s.Required() {
				return artifact, totalSteps, skipped, &InputError{Stage: "transform", Err: fmt.Errorf("step %q transform: %w", s.Name(), err)}
			}
			stepCtx.Logger.Warn("step transform warning", "step", s.Name(), "error", err)
			skipped = append(skipped, skippedStepEntry(s.Name(), err))
			continue
		}
		artifact = result
		if n, ok := s.(OutputNamer); ok {
			if name := n.OutputName(artifact.Filename); name != "" && name != artifact.Filename {
				artifact.Filename = name
			}
		}
		if k := KindForFilename(artifact.Filename); k != artifact.Kind {
			artifact.Kind = k
			artifact.ContentType = k.ContentType()
		}
	}
	return artifact, totalSteps, skipped, nil
}

func enabledVars(vars map[string]string) map[string]bool {
	out := make(map[string]bool, len(vars))
	for k := range vars {
		out[k] = true
	}
	return out
}

func escapeCStringLiteral(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			sb.WriteString(`\\`)
		case '"':
			sb.WriteString(`\"`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		case 0:
			continue
		default:
			if c < 0x20 || c == 0x7f {
				continue
			}
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func baseTemplateVars(p BuildParams) map[string]string {
	mid := len(p.CallbackPubN) / 2
	targetLabel := p.TargetLabel
	if targetLabel == "" {
		targetLabel = "test"
	}
	return map[string]string{
		"{{SERVER_IP}}":         escapeCStringLiteral(strings.TrimSpace(p.ServerIP)),
		"{{SERVER_PORT}}":       fmt.Sprintf("%d", p.ServerPort),
		"{{PAYLOAD_ID}}":        escapeCStringLiteral(strings.TrimSpace(p.PayloadID)),
		"{{TARGET_LABEL}}":      escapeCStringLiteral(targetLabel),
		"{{BEACON_PUBKEY_N_A}}": p.CallbackPubN[:mid],
		"{{BEACON_PUBKEY_N_B}}": p.CallbackPubN[mid:],
		"{{BEACON_PUBKEY_E}}":   p.CallbackPubE,
	}
}

const (
	slotPrefix         = "__FTSLOT1_"
	SlotPayloadID      = "PAYLOAD_ID"
	SlotTargetLabel    = "TARGET_LABEL"
	slotPayloadIDLen   = 64
	slotTargetLabelLen = 256

	peSectionHeaderSize        = 40
	imgScnCntUninitializedData = 0x00000080
	imgScnMemRead              = 0x40000000
)

type slotSpec struct {
	name string
	size int
}

var (
	slotMarkerByName = map[string]slotSpec{
		"{{PAYLOAD_ID}}":   {SlotPayloadID, slotPayloadIDLen},
		"{{TARGET_LABEL}}": {SlotTargetLabel, slotTargetLabelLen},
	}
	slotUsePatterns = func() map[string]*regexp.Regexp {
		out := make(map[string]*regexp.Regexp, len(slotMarkerByName))
		for token := range slotMarkerByName {
			out[token] = regexp.MustCompile(`slot_value\s*\(\s*"?` + regexp.QuoteMeta(token))
		}
		return out
	}()
	slotMarkerBytes = map[slotSpec][]byte{
		{SlotPayloadID, slotPayloadIDLen}:     []byte(slotMarker(slotSpec{SlotPayloadID, slotPayloadIDLen})),
		{SlotTargetLabel, slotTargetLabelLen}: []byte(slotMarker(slotSpec{SlotTargetLabel, slotTargetLabelLen})),
	}
)

func slotMarker(s slotSpec) string {
	head := slotPrefix + s.name + "__"
	if len(head) >= s.size {
		panic(fmt.Sprintf("exebuild: slot %q head %d exceeds size %d", s.name, len(head), s.size))
	}
	return head + strings.Repeat("0", s.size-len(head))
}

func requiredSlots(templateSource string) map[string]slotSpec {
	out := make(map[string]slotSpec)
	for token, spec := range slotMarkerByName {
		if strings.Contains(templateSource, token) {
			out[token] = spec
		}
	}
	return out
}

func slotGuard(templateSource string) bool {
	for token, use := range slotUsePatterns {
		if total := strings.Count(templateSource, token); total > 0 && len(use.FindAllStringIndex(templateSource, -1)) < total {
			return false
		}
	}
	return true
}

func findSlotOffsets(data []byte, marker string) []int {
	m := []byte(marker)
	ranges, ok := peLoadableRanges(data)
	if !ok {
		logutil.Warnf("exebuild: 产物不是 PE 映像, 身份槽搜索退化为全文件扫描")
		ranges = [][2]int{{0, len(data)}}
	}
	var offsets []int
	for _, r := range ranges {
		for off := r[0]; off+len(m) <= r[1]; {
			idx := bytes.Index(data[off:r[1]], m)
			if idx < 0 {
				break
			}
			off += idx
			offsets = append(offsets, off)
			off += len(m)
		}
	}
	return offsets
}

func markerBytesFor(spec slotSpec) []byte {
	if m, ok := slotMarkerBytes[spec]; ok {
		return m
	}
	return []byte(slotMarker(spec))
}

func patchSlotBytes(data, marker []byte, offsets []int, value string) error {
	if len(value) >= len(marker) {
		return fmt.Errorf("slot value %d bytes exceeds slot %d bytes", len(value), len(marker))
	}
	for _, off := range offsets {
		end := off + len(marker)
		if end > len(data) || !bytes.Equal(data[off:end], marker) {
			return fmt.Errorf("slot marker corrupted at offset %d", off)
		}
		copy(data[off:end], value)
		clear(data[off+len(value) : end])
	}
	return nil
}

func peLoadableRanges(data []byte) ([][2]int, bool) {
	if len(data) < 0x40 || string(data[:2]) != "MZ" {
		return nil, false
	}
	peOff := int(binary.LittleEndian.Uint32(data[0x3C:0x40]))
	if peOff <= 0 || peOff+24 > len(data) || string(data[peOff:peOff+4]) != "PE\x00\x00" {
		return nil, false
	}
	coff := peOff + 4
	numSections := int(binary.LittleEndian.Uint16(data[coff+2 : coff+4]))
	optSize := int(binary.LittleEndian.Uint16(data[coff+16 : coff+18]))
	opt := coff + 20
	if numSections <= 0 || numSections > 96 || optSize < 2 || opt+optSize > len(data) {
		return nil, false
	}
	if magic := binary.LittleEndian.Uint16(data[opt : opt+2]); magic != 0x10B && magic != 0x20B {
		return nil, false
	}
	sec := opt + optSize
	if sec+numSections*peSectionHeaderSize > len(data) {
		return nil, false
	}
	ranges := make([][2]int, 0, numSections)
	for i := 0; i < numSections; i++ {
		h := data[sec+i*peSectionHeaderSize : sec+(i+1)*peSectionHeaderSize]
		rawSize := int(binary.LittleEndian.Uint32(h[16:20]))
		rawPtr := int(binary.LittleEndian.Uint32(h[20:24]))
		ch := binary.LittleEndian.Uint32(h[36:40])
		if rawSize == 0 || rawPtr == 0 || ch&imgScnCntUninitializedData != 0 || ch&imgScnMemRead == 0 || rawPtr >= len(data) {
			continue
		}
		hi := min(rawPtr+rawSize, len(data))
		if hi > rawPtr {
			ranges = append(ranges, [2]int{rawPtr, hi})
		}
	}
	return ranges, true
}

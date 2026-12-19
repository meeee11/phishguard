package exebuild

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fishtool/internal/doctime"
	domainexetools "fishtool/internal/domain/exetools"
	"fishtool/internal/logutil"
)

type Compiler interface {
	Compile(ctx context.Context, source string) ([]byte, error)
}

type Stage string

const (
	StagePrepare   Stage = "prepare"
	StageRender    Stage = "render"
	StageInject    Stage = "inject"
	StageCompile   Stage = "compile"
	StageTransform Stage = "transform"
	StagePackage   Stage = "package"
	StageVerify    Stage = "verify"
)

var stageOrder = []Stage{StagePrepare, StageRender, StageInject, StageCompile, StageTransform, StagePackage, StageVerify}

func stageOrdinal(s Stage) int {
	for i, st := range stageOrder {
		if st == s {
			return i
		}
	}
	return 99
}

type BuildPhase string

const (
	PhaseBase   BuildPhase = "base"
	PhaseTarget BuildPhase = "target"
)

type PhaseProvider interface{ Phase() BuildPhase }

func StepPhase(s Step) BuildPhase {
	if p, ok := s.(PhaseProvider); ok {
		if ph := p.Phase(); ph == PhaseBase || ph == PhaseTarget {
			return ph
		}
	}
	return PhaseTarget
}

type Kind string

const (
	KindEXE Kind = "exe"
	KindZIP Kind = "zip"
)

func (k Kind) ContentType() string {
	if k == KindZIP {
		return "application/zip"
	}
	return "application/x-msdownload"
}

func KindForFilename(name string) Kind {
	if strings.EqualFold(filepath.Ext(name), ".zip") {
		return KindZIP
	}
	return KindEXE
}

type Artifact struct {
	Data        []byte        `json:"-"`
	Filename    string        `json:"filename"`
	ContentType string        `json:"content_type"`
	Kind        Kind          `json:"kind"`
	Metadata    BuildMetadata `json:"metadata"`
}

type BuildMetadata struct {
	CodeTemplateID string           `json:"code_template_id,omitempty"`
	ProfileID      string           `json:"profile_id,omitempty"`
	PayloadID      string           `json:"payload_id,omitempty"`
	StepNames      []string         `json:"step_names,omitempty"`
	AttachmentIDs  []string         `json:"attachment_ids,omitempty"`
	CampaignID     string           `json:"campaign_id,omitempty"`
	TargetID       string           `json:"target_id,omitempty"`
	SlotOffsets    map[string][]int `json:"slot_offsets,omitempty"`
}

func NewArtifact(data []byte, filename string) Artifact {
	if filename == "" {
		filename = DefaultOutputName
	}
	return Artifact{Data: data, Filename: filename, ContentType: KindEXE.ContentType(), Kind: KindEXE}
}

type Template struct {
	Name            string
	Label           string
	Description     string
	InjectionPoints []InjectPoint
	Source          string
}

const (
	TemplateFireAndForget = "beacon_fire_and_forget"
	DefaultOutputName     = "beacon.exe"
)

type InjectPoint string

const (
	InjectGlobals     InjectPoint = "STEP_GLOBALS"
	InjectFunctions   InjectPoint = "STEP_FUNCTIONS"
	InjectInit        InjectPoint = "STEP_INIT"
	InjectCollect     InjectPoint = "STEP_COLLECT"
	InjectJSONFields  InjectPoint = "STEP_JSON_FIELDS"
	InjectAfterReport InjectPoint = "STEP_AFTER_REPORT"
	InjectCleanup     InjectPoint = "STEP_CLEANUP"
)

func AllInjectPoints() []InjectPoint {
	return []InjectPoint{InjectGlobals, InjectFunctions, InjectInit, InjectCollect, InjectJSONFields, InjectAfterReport, InjectCleanup}
}

func Marker(p InjectPoint) string { return "{{" + string(p) + "}}" }

func MarkerList(pts []InjectPoint) []string {
	out := make([]string, len(pts))
	for i, p := range pts {
		out[i] = Marker(p)
	}
	return out
}

type Injection struct{ Code map[InjectPoint]string }

type StepDefinition interface {
	Name() string
	Label() string
	Description() string
	Schema() json.RawMessage
	New(params json.RawMessage) (Step, error)
}

type Step interface {
	Name() string
	Stage() Stage
	Priority() int
	Required() bool
	Validate(ctx StepContext) error
	TemplateVars(ctx StepContext) map[string]string
	Inject(ctx StepContext) (Injection, error)
	Transform(ctx StepContext, input Artifact) (Artifact, error)
}

type OutputNamer interface{ OutputName(current string) string }
type RequiresProvider interface{ Requires() []InjectPoint }
type TemplateVarsProvider interface{ TemplateVarKeys() []string }
type TemplateContractProvider interface{ TemplateContract() []string }

type DefSpec struct {
	DefName, DefLabel, DefDesc string
	DefSchema                  json.RawMessage
	NewStep                    func(params json.RawMessage) (Step, error)
}

func (d DefSpec) Name() string                             { return d.DefName }
func (d DefSpec) Label() string                            { return d.DefLabel }
func (d DefSpec) Description() string                      { return d.DefDesc }
func (d DefSpec) Schema() json.RawMessage                  { return d.DefSchema }
func (d DefSpec) New(params json.RawMessage) (Step, error) { return d.NewStep(params) }

type BaseStep struct{}

func (BaseStep) Required() bool                                         { return false }
func (BaseStep) Validate(StepContext) error                             { return nil }
func (BaseStep) TemplateVars(StepContext) map[string]string             { return nil }
func (BaseStep) Inject(StepContext) (Injection, error)                  { return Injection{}, nil }
func (BaseStep) Transform(_ StepContext, in Artifact) (Artifact, error) { return in, nil }

func UnmarshalStepParams(stepName string, params json.RawMessage, dst any) error {
	if len(params) == 0 {
		return nil
	}
	if err := json.Unmarshal(params, dst); err != nil {
		return fmt.Errorf("exebuild/%s: parse params: %w", stepName, err)
	}
	return nil
}

type StepConfig struct {
	Step   string          `json:"step"`
	Params json.RawMessage `json:"params,omitempty"`
}

func ParseStepConfigs(raw string) ([]StepConfig, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var steps []StepConfig
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return nil, err
	}
	for i := range steps {
		steps[i].Step = strings.TrimSpace(steps[i].Step)
		if steps[i].Step == "" {
			return nil, fmt.Errorf("step[%d] name is required", i)
		}
	}
	return steps, nil
}

type AttachmentResolver func(attachmentID string) (data []byte, name string, err error)

type PEProcessor interface {
	AddSignature(exePath string, sigData []byte) ([]byte, error)
	ReplaceIcon(exePath, icoPath string) ([]byte, error)
	CopyAllResources(srcPath, dstPath string) ([]byte, error)
	StripManifest(exePath string) ([]byte, error)
}

type BuildLogger interface {
	Info(msg string, kv ...any)
	Warn(msg string, kv ...any)
	Error(msg string, kv ...any)
}

type TargetContext struct {
	CampaignID, TargetID, TargetLabel, TrackingToken, Email string
}

type StepContext struct {
	WorkDir, TemplateName string
	Target                TargetContext
	Attachments           AttachmentResolver
	PE                    PEProcessor
	Logger                BuildLogger
	VarOwners             map[string]string
}

func (ctx StepContext) WriteWorkFile(name string, data []byte) (string, error) {
	if ctx.WorkDir == "" {
		return "", fmt.Errorf("work directory not configured for this build")
	}
	path := filepath.Join(ctx.WorkDir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("write work file %s: %w", name, err)
	}
	return path, nil
}

func (ctx StepContext) PEApply(input Artifact, workName string, fn func(path string) ([]byte, error)) ([]byte, error) {
	if ctx.PE == nil {
		return nil, fmt.Errorf("PE processor not configured")
	}
	exePath, err := ctx.WriteWorkFile(workName, input.Data)
	if err != nil {
		return nil, err
	}
	return fn(exePath)
}

func (ctx StepContext) PETransformWithAttachment(stepName, attID, attWorkName string, input Artifact, fn func(exePath, attPath string, attData []byte) ([]byte, error)) (Artifact, error) {
	if ctx.PE == nil {
		logutil.Warnf("exebuild/%s: PE processor unavailable; skipping", stepName)
		return input, nil
	}
	var attData []byte
	var attPath string
	if attID != "" {
		var err error
		if attData, _, err = ctx.Attachments(attID); err != nil {
			return input, err
		}
		if len(attData) == 0 {
			return input, nil
		}
		if attWorkName != "" {
			if attPath, err = ctx.WriteWorkFile(attWorkName, attData); err != nil {
				return input, err
			}
		}
	}
	res, err := ctx.PEApply(input, "beacon.exe", func(exePath string) ([]byte, error) {
		return fn(exePath, attPath, attData)
	})
	if err != nil {
		return input, err
	}
	out := input
	out.Data = res
	return out, nil
}

type stdLogger struct{}

func formatKV(msg string, kv []any) string {
	if len(kv) == 0 {
		return msg
	}
	var sb strings.Builder
	sb.WriteString(msg)
	for i := 0; i < len(kv); i += 2 {
		sb.WriteByte(' ')
		fmt.Fprint(&sb, kv[i])
		if i+1 < len(kv) {
			sb.WriteByte('=')
			fmt.Fprint(&sb, kv[i+1])
		}
	}
	return sb.String()
}

func (stdLogger) Info(msg string, kv ...any)  { logutil.Infof("exebuild: %s", formatKV(msg, kv)) }
func (stdLogger) Warn(msg string, kv ...any)  { logutil.Warnf("exebuild: %s", formatKV(msg, kv)) }
func (stdLogger) Error(msg string, kv ...any) { logutil.Errorf("exebuild: %s", formatKV(msg, kv)) }

type BuildRequest struct {
	CodeTemplateID, ProfileID, ListenerID             string
	ProfileIDSet, InlineStepsSet                      bool
	CampaignID, TargetID, TargetLabel, TrackingToken  string
	TargetEmail, OverrideServerIP, OverrideOutputName string
	OverrideServerPort                                *int
	InlineSteps                                       []StepConfig
}

type CampaignAttachmentRequest struct {
	CodeTemplateID, CampaignID, TargetID, TargetLabel, TrackingToken string
	OverrideServerIP, OverrideOutputName, ProfileID                  string
	OverrideServerPort                                               *int
	InlineSteps                                                      []StepConfig
	InlineStepsSet, ProfileIDSet                                     bool
}

type BuildParams struct {
	ServerIP, OutputName, PayloadID, TargetLabel, CallbackPubN, CallbackPubE string
	ServerPort                                                               int
}

func resolveString(req, codeTemplate, listener, defaultVal string) string {
	for _, s := range []string{req, codeTemplate} {
		if s != "" {
			return s
		}
	}
	if listener != "" && listener != "0.0.0.0" {
		return listener
	}
	return defaultVal
}

func resolveInt(req *int, codeTemplate, listener, defaultVal int) int {
	if req != nil && *req > 0 && *req <= 65535 {
		return *req
	}
	for _, v := range []int{codeTemplate, listener} {
		if v > 0 && v <= 65535 {
			return v
		}
	}
	return defaultVal
}

func ResolveBuildParams(req BuildRequest, ctServerIP string, ctServerPort int, ctOutputName string, listenerAddr string, listenerPort int) (BuildParams, error) {
	payloadID, err := generatePayloadID()
	if err != nil {
		return BuildParams{}, err
	}
	return BuildParams{
		ServerIP:    resolveString(req.OverrideServerIP, ctServerIP, listenerAddr, "127.0.0.1"),
		ServerPort:  resolveInt(req.OverrideServerPort, ctServerPort, listenerPort, 443),
		OutputName:  resolveString(req.OverrideOutputName, ctOutputName, "", DefaultOutputName),
		TargetLabel: req.TargetLabel,
		PayloadID:   payloadID,
	}, nil
}

func generatePayloadID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate payload id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

type BuildAuditStore interface {
	WriteBuildAudit(ctx context.Context, a domainexetools.BuildAudit) error
	ListBuildAudits(ctx context.Context, codeTemplateID, result, q string, page, pageSize int) ([]domainexetools.BuildAudit, int, error)
}

func baseAudit(meta BuildMetadata, result string, durationMs int64) domainexetools.BuildAudit {
	return domainexetools.BuildAudit{
		CodeTemplateID: meta.CodeTemplateID, ProfileID: meta.ProfileID,
		StepNames: meta.StepNames, AttachmentIDs: meta.AttachmentIDs,
		CampaignID: meta.CampaignID, TargetID: meta.TargetID,
		Result: result, DurationMs: durationMs, CreatedAt: doctime.Now(),
	}
}

func NewSuccessAudit(meta BuildMetadata, kind Kind, payloadID string, durationMs int64) domainexetools.BuildAudit {
	a := baseAudit(meta, "success", durationMs)
	a.OutputKind, a.PayloadID = string(kind), payloadID
	return a
}

func NewFailureAudit(meta BuildMetadata, errMsg string, durationMs int64) domainexetools.BuildAudit {
	a := baseAudit(meta, "failure", durationMs)
	a.ErrorMessage = errMsg
	return a
}

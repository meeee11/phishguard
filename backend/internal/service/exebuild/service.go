package exebuild

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	domainexetools "fishtool/internal/domain/exetools"
	"fishtool/internal/logutil"
	"fishtool/internal/service/events"
	"fishtool/internal/store"
)

type CodeTemplateStore interface {
	GetCodeTemplate(ctx context.Context, id string) (store.CodeTemplate, error)
}

type ProfileStore interface {
	GetProfile(ctx context.Context, id string) (store.PostProcessProfile, error)
}

type ListenerStore interface {
	GetListener(ctx context.Context, id string) (store.BeaconListener, error)
}

type Service struct {
	compiler    Compiler
	registry    *StepRegistry
	templates   map[string]Template
	ctStore     CodeTemplateStore
	profStore   ProfileStore
	listenStore ListenerStore
	auditStore  BuildAuditStore
	attachments AttachmentResolver
	peProc      PEProcessor
	broker      *events.Broker
	baseCache   *baseCache
	compilerKey string
	beaconPubN  string
	beaconPubE  string
}

func New(compiler Compiler) *Service {
	return &Service{
		compiler:    compiler,
		registry:    NewStepRegistry(),
		templates:   make(map[string]Template),
		baseCache:   newBaseCache(),
		compilerKey: compilerIdentity(compiler),
	}
}

func compilerIdentity(c Compiler) string {
	if c == nil {
		return "nil"
	}
	id := fmt.Sprintf("%T", c)
	if v, ok := c.(interface{ CompilerVersion() string }); ok {
		if ver := v.CompilerVersion(); ver != "" {
			id += ":" + ver
		}
	}
	return id
}

func (s *Service) SetCodeTemplateStore(st CodeTemplateStore)  { s.ctStore = st }
func (s *Service) SetProfileStore(st ProfileStore)            { s.profStore = st }
func (s *Service) SetListenerStore(st ListenerStore)          { s.listenStore = st }
func (s *Service) SetAuditStore(st BuildAuditStore)           { s.auditStore = st }
func (s *Service) SetAttachmentResolver(r AttachmentResolver) { s.attachments = r }
func (s *Service) SetPEProcessor(p PEProcessor)               { s.peProc = p }
func (s *Service) SetBroker(b *events.Broker)                 { s.broker = b }
func (s *Service) SetBeaconPublicKey(nHex, eHex string)       { s.beaconPubN, s.beaconPubE = nHex, eHex }
func (s *Service) RegisterDefinition(def StepDefinition)      { s.registry.Register(def) }
func (s *Service) RegisterTemplate(tmpl Template)             { s.templates[tmpl.Name] = tmpl }
func (s *Service) ListDefinitions() []StepDefinitionMeta      { return s.registry.List() }

func (s *Service) BuildFromTemplate(ctx context.Context, req BuildRequest) (*Artifact, error) {
	return s.buildTwoPhase(ctx, req)
}

func (s *Service) BuildCampaignAttachment(ctx context.Context, req CampaignAttachmentRequest) (*Artifact, error) {
	return s.buildTwoPhase(ctx, campaignBuildRequest(req))
}

func (s *Service) buildTwoPhase(ctx context.Context, req BuildRequest) (*Artifact, error) {
	resolved, err := s.resolveBuild(ctx, req)
	if err != nil {
		return nil, err
	}
	key := s.baseCacheKey(resolved)
	entry, err := s.baseCache.getOrBuild(ctx, key, func(buildCtx context.Context) (*baseBuildEntry, error) {
		return s.buildBaseEntry(buildCtx, resolved, key)
	})
	if err != nil {
		return nil, err
	}
	if entry.fallback {
		return s.buildResolved(ctx, req, resolved)
	}
	return s.patchAndPackage(ctx, resolved, entry, req)
}

func campaignBuildRequest(req CampaignAttachmentRequest) BuildRequest {
	return BuildRequest{
		CodeTemplateID: req.CodeTemplateID, CampaignID: req.CampaignID,
		TargetID: req.TargetID, TargetLabel: req.TargetLabel, TrackingToken: req.TrackingToken,
		OverrideServerIP: req.OverrideServerIP, OverrideServerPort: req.OverrideServerPort,
		OverrideOutputName: req.OverrideOutputName, InlineSteps: req.InlineSteps,
		InlineStepsSet: req.InlineStepsSet, ProfileID: req.ProfileID, ProfileIDSet: req.ProfileIDSet,
	}
}

func (s *Service) CheckCampaignAttachment(ctx context.Context, req CampaignAttachmentRequest) error {
	if strings.TrimSpace(req.CodeTemplateID) == "" {
		return nil
	}
	if s.ctStore == nil {
		return fmt.Errorf("code template store not configured")
	}
	if s.compiler == nil {
		return fmt.Errorf("compiler not configured")
	}
	if checker, ok := s.compiler.(interface{ CheckMinGW() error }); ok {
		if err := checker.CheckMinGW(); err != nil {
			return fmt.Errorf("mingw check: %w", err)
		}
	}
	resolved, err := s.resolveBuild(ctx, BuildRequest{
		CodeTemplateID: req.CodeTemplateID, CampaignID: req.CampaignID,
		TargetID: req.TargetID, TargetLabel: req.TargetLabel, TrackingToken: req.TrackingToken,
	})
	if err != nil {
		return err
	}
	return s.validateStepAttachments(resolved.configs)
}

func (s *Service) buildResolved(ctx context.Context, req BuildRequest, resolved *resolvedBuild) (*Artifact, error) {
	start := time.Now()
	workDir, err := os.MkdirTemp("", "exebuild-build-*")
	if err != nil {
		return nil, &InputError{Stage: "config", Err: fmt.Errorf("create work dir: %w", err)}
	}
	defer os.RemoveAll(workDir)
	stepCtx := resolved.stepCtx
	stepCtx.WorkDir = workDir

	artifact, err := NewPipeline(s.compiler).Build(ctx, resolved.tmpl, resolved.params, resolved.steps, stepCtx)
	if artifact != nil {
		artifact.Metadata = mergeBuildMetadata(resolved.meta, artifact.Metadata)
	}
	s.recordAudit(ctx, domainexetools.BuildKindFull, artifact, resolved.meta, err, time.Since(start).Milliseconds())
	if err != nil {
		return nil, err
	}
	return artifact, nil
}

type resolvedBuild struct {
	ct                store.CodeTemplate
	tmpl              Template
	params            BuildParams
	steps             []Step
	configs           []StepConfig
	stepCtx           StepContext
	meta              BuildMetadata
	resolvedProfileID string
}

func (s *Service) resolveBuild(ctx context.Context, req BuildRequest) (*resolvedBuild, error) {
	var ct store.CodeTemplate
	var tmpl Template
	if req.CodeTemplateID != "" {
		if s.ctStore == nil {
			return nil, fmt.Errorf("code template store not configured")
		}
		var err error
		if ct, err = s.ctStore.GetCodeTemplate(ctx, req.CodeTemplateID); err != nil {
			return nil, fmt.Errorf("get code template: %w", err)
		}
		tmpl = s.getTemplate(ct)
	} else {
		ft, ok := s.templates[TemplateFireAndForget]
		if !ok {
			return nil, &InputError{Stage: "config", Err: fmt.Errorf("no default template registered and no code_template_id provided")}
		}
		tmpl, ct = ft, store.CodeTemplate{OutputName: DefaultOutputName}
	}
	if strings.TrimSpace(tmpl.Source) == "" {
		return nil, &InputError{Stage: "config", Err: fmt.Errorf("code template source is empty")}
	}

	var listenerAddr string
	var listenerPort int
	if req.ListenerID != "" && s.listenStore != nil {
		if l, err := s.listenStore.GetListener(ctx, req.ListenerID); err == nil {
			listenerAddr, listenerPort = l.BindAddr, l.Port
		}
	}

	params, err := ResolveBuildParams(req, ct.ServerIP, ct.ServerPort, ct.OutputName, listenerAddr, listenerPort)
	if err != nil {
		return nil, &InputError{Stage: "config", Err: err}
	}
	params.CallbackPubN, params.CallbackPubE = s.beaconPubN, s.beaconPubE
	if params.CallbackPubN == "" || params.CallbackPubE == "" {
		return nil, &InputError{Stage: "config", Err: fmt.Errorf("beacon public key not configured on server")}
	}
	if !strings.Contains(tmpl.Source, "beacon::") {
		return nil, &InputError{Stage: "config", Err: fmt.Errorf("模板未使用 beacon 加密接口（强制加密）。请在模板中调用 beacon::send_json / beacon::send_file 等接口（见 docs/custom-cpp-template.md）")}
	}

	if req.ProfileIDSet || req.ProfileID != "" {
		ct.PostProcessProfileID = req.ProfileID
	}
	if req.InlineStepsSet {
		ct.PostProcess = ""
	}
	configs, resolvedProfileID, err := s.resolveStepConfigs(ctx, ct, req.InlineSteps, req.InlineStepsSet)
	if err != nil {
		return nil, &InputError{Stage: "config", Err: fmt.Errorf("resolve step configs: %w", err)}
	}
	var steps []Step
	if len(configs) > 0 {
		if steps, err = s.registry.Resolve(configs); err != nil {
			return nil, &InputError{Stage: "config", Err: fmt.Errorf("resolve steps: %w", err)}
		}
	}

	stepCtx := StepContext{
		TemplateName: tmpl.Name,
		Target: TargetContext{
			CampaignID: req.CampaignID, TargetID: req.TargetID, TargetLabel: req.TargetLabel,
			TrackingToken: req.TrackingToken, Email: req.TargetEmail,
		},
		Attachments: s.attachments,
		PE:          s.peProc,
		Logger:      &stdLogger{},
		VarOwners:   s.registry.TemplateVarOwners(),
	}
	if err := ValidateCompatibility(steps, tmpl); err != nil {
		return nil, &InputError{Stage: "validate", Err: err}
	}
	for _, step := range steps {
		if err := step.Validate(stepCtx); err != nil {
			if step.Required() {
				return nil, &InputError{Stage: "validate", Err: fmt.Errorf("step %q validation failed: %w", step.Name(), err)}
			}
			logutil.Warnf("exebuild: 步骤 %q 校验警告: %v", step.Name(), err)
		}
	}

	return &resolvedBuild{
		ct: ct, tmpl: tmpl, params: params, steps: steps, configs: configs, stepCtx: stepCtx,
		meta:              s.buildMetadata(req, ct, steps, configs, resolvedProfileID, params.PayloadID),
		resolvedProfileID: resolvedProfileID,
	}, nil
}

func (s *Service) resolveStepConfigs(ctx context.Context, ct store.CodeTemplate, inlineSteps []StepConfig, inlineStepsSet bool) ([]StepConfig, string, error) {
	if inlineStepsSet {
		return inlineSteps, "", nil
	}
	if ct.PostProcessProfileID != "" {
		if s.profStore == nil {
			return nil, "", fmt.Errorf("profile store not configured")
		}
		profile, err := s.profStore.GetProfile(ctx, ct.PostProcessProfileID)
		if err != nil {
			return nil, "", fmt.Errorf("get profile %s: %w", ct.PostProcessProfileID, err)
		}
		if strings.TrimSpace(profile.Config) == "" {
			return nil, profile.ID, nil
		}
		configs, err := ParseStepConfigs(profile.Config)
		if err != nil {
			return nil, "", fmt.Errorf("profile %s config: %w", profile.ID, err)
		}
		return configs, profile.ID, nil
	}
	if raw := strings.TrimSpace(ct.PostProcess); raw != "" && raw != "[]" {
		configs, err := ParseStepConfigs(raw)
		if err != nil {
			return nil, "", fmt.Errorf("code template post_process: %w", err)
		}
		return configs, "", nil
	}
	return nil, "", nil
}

func (s *Service) getTemplate(ct store.CodeTemplate) Template {
	if tmpl, ok := s.templates[TemplateFireAndForget]; ok {
		if strings.TrimSpace(ct.Code) != "" {
			tmpl.Source = ct.Code
		}
		return tmpl
	}
	return Template{
		Name: TemplateFireAndForget, Label: "Custom", Description: "User-defined beacon template",
		InjectionPoints: AllInjectPoints(), Source: ct.Code,
	}
}

func (s *Service) buildMetadata(req BuildRequest, ct store.CodeTemplate, steps []Step, configs []StepConfig, resolvedProfileID, payloadID string) BuildMetadata {
	profileID := req.ProfileID
	if profileID == "" {
		profileID = resolvedProfileID
	}
	if profileID == "" {
		profileID = ct.PostProcessProfileID
	}
	names := make([]string, 0, len(steps))
	for _, step := range steps {
		if step != nil {
			names = appendUnique(names, step.Name())
		}
	}
	return BuildMetadata{
		CodeTemplateID: req.CodeTemplateID, ProfileID: profileID, PayloadID: payloadID,
		CampaignID: req.CampaignID, TargetID: req.TargetID, StepNames: names,
		AttachmentIDs: AttachmentIDsFromConfigs(configs, s.registry.Get),
	}
}

func (s *Service) validateStepAttachments(configs []StepConfig) error {
	ids := AttachmentIDsFromConfigs(configs, s.registry.Get)
	if len(ids) == 0 {
		return nil
	}
	if s.attachments == nil {
		return fmt.Errorf("attachment resolver not configured")
	}
	for _, id := range ids {
		if _, _, err := s.attachments(id); err != nil {
			return fmt.Errorf("attachment %s: %w", id, err)
		}
	}
	return nil
}

func mergeBuildMetadata(base, extra BuildMetadata) BuildMetadata {
	out := base
	setIf := func(dst *string, src string) {
		if src != "" {
			*dst = src
		}
	}
	setIf(&out.CodeTemplateID, extra.CodeTemplateID)
	setIf(&out.ProfileID, extra.ProfileID)
	setIf(&out.PayloadID, extra.PayloadID)
	setIf(&out.CampaignID, extra.CampaignID)
	setIf(&out.TargetID, extra.TargetID)
	for _, name := range extra.StepNames {
		out.StepNames = appendUnique(out.StepNames, name)
	}
	for _, id := range extra.AttachmentIDs {
		out.AttachmentIDs = appendUnique(out.AttachmentIDs, id)
	}
	return out
}

func appendUnique(values []string, value string) []string {
	if value == "" || slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}

func (s *Service) recordAudit(ctx context.Context, kind string, artifact *Artifact, meta BuildMetadata, buildErr error, durationMs int64) {
	if s.auditStore == nil {
		return
	}
	var audit domainexetools.BuildAudit
	switch {
	case buildErr != nil:
		audit = NewFailureAudit(meta, buildErr.Error(), durationMs)
	case artifact == nil:
		audit = NewFailureAudit(meta, "build returned nil artifact", durationMs)
	default:
		meta = mergeBuildMetadata(meta, artifact.Metadata)
		audit = NewSuccessAudit(meta, artifact.Kind, meta.PayloadID, durationMs)
	}
	audit.BuildKind = kind
	if err := s.auditStore.WriteBuildAudit(ctx, audit); err != nil {
		logutil.Warnf("exebuild: write audit: %v", err)
	}
	if s.broker != nil {
		s.broker.Publish(events.Event{Topic: events.TopicExeTools, Type: events.TypeExeToolsBuild, CampaignID: meta.CampaignID})
	}
}

var sensitiveLogKeys = map[string]bool{
	"password": true, "zip_password": true, "api_key": true, "apikey": true,
	"secret": true, "token": true, "passphrase": true,
}

func maskSensitiveJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return trimmed
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return fmt.Sprintf("<%d bytes, 未脱敏省略>", len(trimmed))
	}
	for k, v := range obj {
		if sensitiveLogKeys[strings.ToLower(strings.TrimSpace(k))] {
			obj[k] = "***"
		} else if nested, ok := v.(map[string]any); ok {
			for k2 := range nested {
				if sensitiveLogKeys[strings.ToLower(strings.TrimSpace(k2))] {
					nested[k2] = "***"
				}
			}
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return fmt.Sprintf("<%d bytes, 未脱敏省略>", len(trimmed))
	}
	return string(out)
}

// Package model defines the v4 declarative payload model: behavior, transport,
// packaging, recipes, revisions, builds, issued payloads and telemetry
// projections. It is pure domain code with no I/O.
package model

import (
	"encoding/json"
	"strings"

	"fishtool/internal/doctime"
)

const SchemaVersion = 4

type Arch string

const (
	ArchX64 Arch = "x64"
	ArchX86 Arch = "x86"
)

func (a Arch) Valid() bool { return a == ArchX64 || a == ArchX86 }

type FieldType string

const (
	FieldString FieldType = "string"
	FieldInt    FieldType = "int"
	FieldBool   FieldType = "bool"
)

// FieldSpec is the contract between a collector module, the profile UI, the
// program compiler and the server-side observation decoder.
type FieldSpec struct {
	Key       string    `json:"key"`
	WireName  string    `json:"wire_name,omitempty"`
	Label     string    `json:"label"`
	Type      FieldType `json:"type"`
	Sensitive bool      `json:"sensitive,omitempty"`
	Canonical bool      `json:"canonical,omitempty"`
	Optional  bool      `json:"optional,omitempty"`
}

type ModuleSpec struct {
	ID           string          `json:"id"`
	Label        string          `json:"label"`
	Description  string          `json:"description"`
	Version      int             `json:"version"`
	SDKVersion   int             `json:"sdk_version"`
	Platforms    []string        `json:"platforms,omitempty"`
	Capabilities []string        `json:"capabilities,omitempty"`
	ParamsSchema json.RawMessage `json:"params_schema,omitempty"`
	Fields       []FieldSpec     `json:"fields"`
}

// ModuleInstance is one configured instance of a collector module.
type ModuleInstance struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params,omitempty"`
	Fields []string        `json:"fields,omitempty"`
}

type RuntimeOptions struct {
	AntiVM              bool `json:"anti_vm,omitempty"`
	SandboxSleepSec     int  `json:"sandbox_sleep_sec,omitempty"`
	WaitForDesktop      bool `json:"wait_for_desktop,omitempty"`
	ExecutionTimeoutSec int  `json:"execution_timeout_sec,omitempty"`
}

// ValueRef references an observation field or carries a literal value.
type ValueRef struct {
	Field   string `json:"field,omitempty"`
	Literal any    `json:"literal,omitempty"`
}

// ConditionNode is a structured boolean expression evaluated by the runtime
// with no dynamic evaluation.
type ConditionNode struct {
	Op              string          `json:"op"` // and | or | not | eq | neq | contains | regex | gt | gte | lt | lte | exists
	LHS             *ValueRef       `json:"lhs,omitempty"`
	RHS             any             `json:"rhs,omitempty"`
	CaseInsensitive bool            `json:"case_insensitive,omitempty"`
	Nodes           []ConditionNode `json:"nodes,omitempty"`
}

// ActionStep is one step in a declarative runtime action plan.
type ActionStep struct {
	Type    string          `json:"type"`
	Params  json.RawMessage `json:"params,omitempty"`
	When    *ConditionNode  `json:"when,omitempty"`
	OnError string          `json:"on_error,omitempty"` // abort (default) | continue
}

// BehaviorProfile is pure behavior logic: no architecture, appearance or
// transport concerns.
type BehaviorProfile struct {
	SchemaVersion int              `json:"schema_version"`
	Modules       []ModuleInstance `json:"modules"`
	Actions       []ActionStep     `json:"actions"`
	Runtime       RuntimeOptions   `json:"runtime,omitempty"`
	SourceMode    string           `json:"source_mode,omitempty"` // declarative | custom
	CustomSource  string           `json:"custom_source,omitempty"`
}

// ResponsePolicy describes client retry behavior for transient failures.
type ResponsePolicy struct {
	MaxRetries    int  `json:"max_retries"`
	BaseBackoffMs int  `json:"base_backoff_ms"`
	MaxBackoffMs  int  `json:"max_backoff_ms"`
	Jitter        bool `json:"jitter"`
}

// TransportProfile controls the HTTP transport shape, payload codec and retry
// policy. The encrypted envelope itself is fixed by the protocol.
type TransportProfile struct {
	SchemaVersion int               `json:"schema_version"`
	Builtin       bool              `json:"builtin,omitempty"`
	Transport     string            `json:"transport"` // https_post
	Method        string            `json:"method,omitempty"`
	Path          string            `json:"path,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	UserAgent     string            `json:"user_agent,omitempty"`
	Codec         string            `json:"codec"` // raw | json_b64 | form_b64
	Response      ResponsePolicy    `json:"response"`
}

type VersionInfoConfig struct {
	FileDescription  string `json:"file_description,omitempty"`
	ProductName      string `json:"product_name,omitempty"`
	CompanyName      string `json:"company_name,omitempty"`
	FileVersion      string `json:"file_version,omitempty"`
	ProductVersion   string `json:"product_version,omitempty"`
	OriginalFilename string `json:"original_filename,omitempty"`
}

// PackageMetadataConfig references appearance assets applied at packaging time.
type PackageMetadataConfig struct {
	IconAttachmentID      string             `json:"icon_attachment_id,omitempty"`
	ResourcesAttachmentID string             `json:"resources_attachment_id,omitempty"`
	StripManifest         bool               `json:"strip_manifest,omitempty"`
	SignatureAttachmentID string             `json:"signature_attachment_id,omitempty"`
	VersionInfo           *VersionInfoConfig `json:"version_info,omitempty"`
}

// DeliveryNode is one file in the delivery tree.
type DeliveryNode struct {
	ID            string `json:"id"`
	Type          string `json:"type"` // executable | document | text | shortcut
	Filename      string `json:"filename"`
	Directory     string `json:"directory,omitempty"`
	NameTransform string `json:"name_transform,omitempty"`
	Source        string `json:"source,omitempty"`
	AssetID       string `json:"asset_id,omitempty"`
	Content       string `json:"content,omitempty"`
	Target        string `json:"target,omitempty"`
	Arguments     string `json:"arguments,omitempty"`
	WorkingDir    string `json:"working_dir,omitempty"`
	Description   string `json:"description,omitempty"`
}

type DeliveryContainer struct {
	Type         string `json:"type"` // none | zip
	Filename     string `json:"filename,omitempty"`
	Compression  string `json:"compression,omitempty"`   // deflate | store
	Encryption   string `json:"encryption,omitempty"`    // none | aes256
	PasswordMode string `json:"password_mode,omitempty"` // none | fixed | per_target
	Password     string `json:"password,omitempty"`
}

type DeliveryProfileConfig struct {
	SchemaVersion int                `json:"schema_version"`
	Entry         string             `json:"entry,omitempty"`
	Nodes         []DeliveryNode     `json:"nodes"`
	Container     *DeliveryContainer `json:"container,omitempty"`
}

// PackagingProfile combines appearance metadata and delivery tree. It never
// carries behavior logic or architecture.
type PackagingProfile struct {
	SchemaVersion int                   `json:"schema_version"`
	Metadata      PackageMetadataConfig `json:"metadata"`
	Delivery      DeliveryProfileConfig `json:"delivery"`
}

type ResourceRef struct {
	ID       string `json:"id"`
	Revision int    `json:"revision,omitempty"`
	Pin      string `json:"pin"` // pinned | latest
}

type RecipeRefs struct {
	Behavior  ResourceRef  `json:"behavior"`
	Packaging ResourceRef  `json:"packaging"`
	Transport *ResourceRef `json:"transport,omitempty"`
}

type EndpointBinding struct {
	ListenerID   string `json:"listener_id,omitempty"`
	CallbackHost string `json:"callback_host,omitempty"`
	CallbackPort int    `json:"callback_port,omitempty"`
}

// BuildRecipe composes immutable behavior/transport/packaging revisions and is
// the single place architecture is defined.
type BuildRecipe struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Revision    int             `json:"revision"`
	Arch        Arch            `json:"arch"`
	Refs        RecipeRefs      `json:"refs"`
	Endpoint    EndpointBinding `json:"endpoint"`
	OutputName  string          `json:"output_name"`
	CreatedAt   doctime.Instant `json:"created_at"`
	UpdatedAt   doctime.Instant `json:"updated_at"`
}

// ProfileRecord is the API/DTO form of a versioned profile resource.
type ProfileRecord struct {
	ID            string          `json:"id"`
	Kind          string          `json:"kind"` // behavior | transport | packaging
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Revision      int             `json:"revision"`
	SchemaVersion int             `json:"schema_version"`
	Builtin       bool            `json:"builtin,omitempty"`
	ConfigJSON    string          `json:"-"`
	Config        json.RawMessage `json:"config,omitempty"`
	CreatedAt     doctime.Instant `json:"created_at"`
	UpdatedAt     doctime.Instant `json:"updated_at"`
}

// ResourceRevision is one immutable snapshot of a versioned resource.
type ResourceRevision struct {
	Kind          string          `json:"kind"`
	ResourceID    string          `json:"resource_id"`
	Revision      int             `json:"revision"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	ContentSHA256 string          `json:"content_sha256"`
	ConfigJSON    string          `json:"-"`
	Config        json.RawMessage `json:"config,omitempty"`
	Note          string          `json:"note,omitempty"`
	CreatedBy     string          `json:"created_by,omitempty"`
	CreatedAt     doctime.Instant `json:"created_at"`
}

// BuildRecord is the append-only build log (success and failure).
type BuildRecord struct {
	ID               string          `json:"id"`
	RecipeID         string          `json:"recipe_id"`
	RecipeRevision   int             `json:"recipe_revision"`
	Arch             string          `json:"arch"`
	BuildKind        string          `json:"build_kind,omitempty"`
	RefsJSON         string          `json:"refs_json,omitempty"`
	EndpointJSON     string          `json:"endpoint_json,omitempty"`
	CampaignID       string          `json:"campaign_id"`
	TargetID         string          `json:"target_id"`
	TargetLabel      string          `json:"target_label"`
	PayloadID        string          `json:"payload_id"`
	Result           string          `json:"result"`
	ErrorMessage     string          `json:"error_message"`
	DurationMs       int64           `json:"duration_ms"`
	HitTier          string          `json:"hit_tier,omitempty"` // none | L0 | L1
	StageTimingsJSON string          `json:"stage_timings_json,omitempty"`
	SnapshotJSON     string          `json:"snapshot_json,omitempty"`
	OutputKind       string          `json:"output_kind"`
	ArtifactFilename string          `json:"artifact_filename"`
	ArtifactSHA256   string          `json:"artifact_sha256"`
	ManifestJSON     string          `json:"manifest_json,omitempty"`
	CreatedAt        doctime.Instant `json:"created_at"`
}

const (
	BuildKindFull   = "full"
	BuildKindTarget = "target"
)

// IssuedPayload is the authoritative callback credential and attribution record.
type IssuedPayload struct {
	PayloadID             string          `json:"payload_id"`
	BuildID               string          `json:"build_id"`
	RecipeID              string          `json:"recipe_id"`
	CampaignID            string          `json:"campaign_id"`
	TargetID              string          `json:"target_id"`
	TargetLabel           string          `json:"target_label"`
	Source                string          `json:"source"`
	KeyID                 string          `json:"key_id"`
	OutputKind            string          `json:"output_kind"`
	ArtifactFilename      string          `json:"artifact_filename"`
	ArtifactSHA256        string          `json:"artifact_sha256"`
	ManifestJSON          string          `json:"manifest_json,omitempty"`
	BehaviorSnapshotJSON  string          `json:"behavior_snapshot_json"`
	TransportSnapshotJSON string          `json:"transport_snapshot_json"`
	PackagingSnapshotJSON string          `json:"packaging_snapshot_json"`
	RecipeSnapshotJSON    string          `json:"recipe_snapshot_json"`
	ArtifactPassword      string          `json:"artifact_password,omitempty"`
	Status                string          `json:"status"`
	RevokedAt             doctime.Instant `json:"revoked_at,omitempty"`
	ExpiresAt             doctime.Instant `json:"expires_at,omitempty"`
	CreatedAt             doctime.Instant `json:"created_at"`
}

const (
	PayloadActive  = "active"
	PayloadExpired = "expired"
)

// Listener is the network endpoint that accepts v4 beacon callbacks.
type Listener struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	BindAddr     string          `json:"bind_addr"`
	CallbackHost string          `json:"callback_host"`
	Port         int             `json:"port"`
	CodecMode    string          `json:"codec_mode,omitempty"` // auto | raw | json_b64 | form_b64
	Status       string          `json:"status"`
	StartedAt    doctime.Instant `json:"started_at,omitempty"`
	CreatedAt    doctime.Instant `json:"created_at"`
	UpdatedAt    doctime.Instant `json:"updated_at"`
}

const (
	ListenerRunning = "running"
	ListenerStopped = "stopped"
)

func (l Listener) EffectiveCallbackHost() string {
	if h := strings.TrimSpace(l.CallbackHost); h != "" {
		return h
	}
	if b := strings.TrimSpace(l.BindAddr); b != "" && b != "0.0.0.0" && b != "::" {
		return b
	}
	return "127.0.0.1"
}

type PayloadRun struct {
	ID            string          `json:"id"`
	PayloadID     string          `json:"payload_id"`
	ListenerID    string          `json:"listener_id"`
	HostID        string          `json:"host_id"`
	SessionID     string          `json:"session_id"`
	SourceIP      string          `json:"source_ip"`
	ClientVersion string          `json:"client_version"`
	StartedAt     doctime.Instant `json:"started_at"`
	ReceivedAt    doctime.Instant `json:"received_at"`
	CreatedAt     doctime.Instant `json:"created_at"`
}

type Observation struct {
	ID            string          `json:"id"`
	RunID         string          `json:"run_id"`
	PayloadID     string          `json:"payload_id"`
	HostID        string          `json:"host_id"`
	Instance      string          `json:"instance"`
	ModuleType    string          `json:"module_type"`
	SchemaVersion int             `json:"schema_version"`
	DataJSON      string          `json:"data_json"`
	CapturedAt    doctime.Instant `json:"captured_at"`
	CreatedAt     doctime.Instant `json:"created_at"`
}

type Host struct {
	ID           string          `json:"id"`
	Fingerprint  string          `json:"fingerprint"`
	Hostname     string          `json:"hostname"`
	Username     string          `json:"username"`
	Domain       string          `json:"domain"`
	OSVersion    string          `json:"os_version"`
	MACAddresses string          `json:"mac_addresses"`
	InternalIPs  string          `json:"internal_ips"`
	PublicIP     string          `json:"public_ip"`
	FirstSeenAt  doctime.Instant `json:"first_seen_at"`
	LastSeenAt   doctime.Instant `json:"last_seen_at"`
	CheckinCount int             `json:"checkin_count"`
	CreatedAt    doctime.Instant `json:"created_at"`
	UpdatedAt    doctime.Instant `json:"updated_at"`
}

type HostPayloadLink struct {
	HostID        string          `json:"host_id"`
	PayloadID     string          `json:"payload_id"`
	CampaignID    string          `json:"campaign_id"`
	TargetID      string          `json:"target_id"`
	TargetLabel   string          `json:"target_label"`
	PayloadStatus string          `json:"payload_status,omitempty"`
	FirstSeenAt   doctime.Instant `json:"first_seen_at"`
	LastSeenAt    doctime.Instant `json:"last_seen_at"`
	CheckinCount  int             `json:"checkin_count"`
}

type HostIdentity struct {
	Kind       string          `json:"kind"`
	ValueHash  string          `json:"value_hash"`
	HostID     string          `json:"host_id"`
	Confidence float64         `json:"confidence"`
	FirstSeen  doctime.Instant `json:"first_seen_at"`
	LastSeen   doctime.Instant `json:"last_seen_at"`
}

type HostMergeConflict struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	ValueHash  string          `json:"value_hash"`
	HostID     string          `json:"host_id"`
	OtherHost  string          `json:"other_host_id"`
	Resolver   string          `json:"resolver_version"`
	DetailJSON string          `json:"detail_json"`
	CreatedAt  doctime.Instant `json:"created_at"`
}

type Evidence struct {
	ID          string          `json:"id"`
	PayloadID   string          `json:"payload_id"`
	RunID       string          `json:"run_id"`
	HostID      string          `json:"host_id"`
	CampaignID  string          `json:"campaign_id"`
	Category    string          `json:"category"`
	Name        string          `json:"name"`
	StorageName string          `json:"storage_name,omitempty"`
	ContentType string          `json:"content_type"`
	SizeBytes   int64           `json:"size_bytes"`
	SHA256      string          `json:"sha256"`
	Pinned      bool            `json:"pinned"`
	ReceivedAt  doctime.Instant `json:"received_at"`
	CreatedAt   doctime.Instant `json:"created_at"`
}

type EvidenceBlob struct {
	SHA256    string          `json:"sha256"`
	SizeBytes int64           `json:"size_bytes"`
	MimeType  string          `json:"mime_type"`
	RelPath   string          `json:"rel_path"`
	RefCount  int             `json:"ref_count"`
	CreatedAt doctime.Instant `json:"created_at"`
}

type EvidenceLink struct {
	ID         string          `json:"id"`
	PayloadID  string          `json:"payload_id"`
	RunID      string          `json:"run_id"`
	HostID     string          `json:"host_id"`
	CampaignID string          `json:"campaign_id"`
	Category   string          `json:"category"`
	Name       string          `json:"name"`
	BlobSHA256 string          `json:"blob_sha256"`
	Pinned     bool            `json:"pinned"`
	ReceivedAt doctime.Instant `json:"received_at"`
	CreatedAt  doctime.Instant `json:"created_at"`
}

// SeqWindow is the per (payload_id, session_id) replay sliding window.
// Bit 0 corresponds to MaxSeq, bit i to MaxSeq-i (i in [0,63]).
type SeqWindow struct {
	MaxSeq uint64
	Bitmap uint64
}

// Accept evaluates a sequence number against a 64-frame sliding window.
// It returns (next, fresh, ok):
//   - ok=false: frame is older than the window (replay outside window)
//   - ok=true, fresh=false: duplicate inside the window (idempotent success)
//   - ok=true, fresh=true: newly accepted sequence
func (w SeqWindow) Accept(seq uint64) (SeqWindow, bool, bool) {
	if seq == 0 {
		return w, false, false
	}
	if w.MaxSeq == 0 {
		return SeqWindow{MaxSeq: seq, Bitmap: 1}, true, true
	}
	if seq > w.MaxSeq {
		shift := seq - w.MaxSeq
		if shift >= 64 {
			return SeqWindow{MaxSeq: seq, Bitmap: 1}, true, true
		}
		next := SeqWindow{MaxSeq: seq, Bitmap: (w.Bitmap << shift) | 1}
		return next, true, true
	}
	diff := w.MaxSeq - seq
	if diff >= 64 {
		return w, false, false
	}
	bit := uint64(1) << diff
	if w.Bitmap&bit != 0 {
		return w, false, true
	}
	next := w
	next.Bitmap |= bit
	return next, true, true
}

// Kind constants for unified revisions.
const (
	KindBehavior  = "behavior"
	KindTransport = "transport"
	KindPackaging = "packaging"
	KindRecipe    = "recipe"
)

func ValidKind(kind string) bool {
	switch kind {
	case KindBehavior, KindTransport, KindPackaging, KindRecipe:
		return true
	}
	return false
}

// Builtin transport preset identifiers.
const (
	BuiltinTransportRawID  = "builtin-https-raw@v1"
	BuiltinTransportJSONID = "builtin-https-json@v1"
	BuiltinTransportFormID = "builtin-https-form@v1"
)

func BuiltinTransportProfiles() []TransportProfile {
	policy := ResponsePolicy{MaxRetries: 3, BaseBackoffMs: 1000, MaxBackoffMs: 30000, Jitter: true}
	return []TransportProfile{
		{SchemaVersion: SchemaVersion, Builtin: true, Transport: "https_post", Method: "POST", Path: "/api/v1/telemetry", Codec: "raw", Response: policy},
		{SchemaVersion: SchemaVersion, Builtin: true, Transport: "https_post", Method: "POST", Path: "/api/v1/telemetry", Codec: "json_b64", Response: policy},
		{SchemaVersion: SchemaVersion, Builtin: true, Transport: "https_post", Method: "POST", Path: "/api/v1/telemetry", Codec: "form_b64", Response: policy},
	}
}

func BuiltinTransportDefaultID() string { return BuiltinTransportRawID }

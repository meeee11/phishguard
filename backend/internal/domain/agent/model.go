// Package agent defines the declarative payload/agent profile, delivery
// profile, wire layout and telemetry domain model shared by the builder
// service, the beacon protocol service and the HTTP API.
package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
)

type Arch string

const (
	ArchX64 Arch = "x64"
	ArchX86 Arch = "x86"
)

func (a Arch) Valid() bool { return a == ArchX64 || a == ArchX86 }

// FieldType describes the JSON value type of a collected field.
type FieldType string

const (
	FieldString FieldType = "string"
	FieldInt    FieldType = "int"
	FieldBool   FieldType = "bool"
)

// FieldSpec is the contract between a collector module, the profile UI, the
// C++ code generator and the server-side observation decoder.
type FieldSpec struct {
	Key       string    `json:"key"`
	WireName  string    `json:"wire_name,omitempty"`
	Label     string    `json:"label"`
	Type      FieldType `json:"type"`
	Sensitive bool      `json:"sensitive,omitempty"`
	Canonical bool      `json:"canonical,omitempty"`
	Optional  bool      `json:"optional,omitempty"`
}

// ModuleSpec describes a collector module in the registry.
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
	Source       string          `json:"-"`
}

// ModuleInstance is one configured instance of a collector module.
type ModuleInstance struct {
	ID     string          `json:"id"` // instance alias, unique within profile
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params,omitempty"`
	Fields []string        `json:"fields,omitempty"` // selected field keys; empty = all default/enabled fields
}

// Action is one step in the declarative runtime action plan.
type Action struct {
	Type    string          `json:"type"`
	Params  json.RawMessage `json:"params,omitempty"`
	When    string          `json:"when,omitempty"`
	OnError string          `json:"on_error,omitempty"` // abort (default) | continue
}

// WireProfile controls how framework message bodies are encoded and how the
// HTTPS request itself is shaped. The crypto envelope is fixed and never
// controlled by this profile.
type WireProfile struct {
	Transport   string            `json:"transport"` // https_post
	Method      string            `json:"method,omitempty"`
	Path        string            `json:"path,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	ContentType string            `json:"content_type,omitempty"`
	UserAgent   string            `json:"user_agent,omitempty"`
	BodyFormat  string            `json:"body_format"` // json | form | ndjson | multipart
	Layout      json.RawMessage   `json:"layout,omitempty"`
	Artifacts   WireArtifacts     `json:"artifacts,omitempty"`
}

type WireArtifacts struct {
	Mode string `json:"mode,omitempty"` // separate (default) | multipart
}

type RuntimeOptions struct {
	AntiVM              bool `json:"anti_vm,omitempty"`
	SandboxSleepSec     int  `json:"sandbox_sleep_sec,omitempty"`
	WaitForDesktop      bool `json:"wait_for_desktop,omitempty"`
	ExecutionTimeoutSec int  `json:"execution_timeout_sec,omitempty"`
}

// ExecutableOptions control PE-level appearance applied to the executable
// artifact before identity slot patching.
type ExecutableOptions struct {
	IconAttachmentID      string `json:"icon_attachment_id,omitempty"`
	ResourcesAttachmentID string `json:"resources_attachment_id,omitempty"`
	StripManifest         bool   `json:"strip_manifest,omitempty"`
	SignatureAttachmentID string `json:"signature_attachment_id,omitempty"`
}

// AgentProfileConfig is the full declarative specification of a payload
// runtime. It is compiled once into a base executable and snapshotted into
// every issued payload.
type AgentProfileConfig struct {
	SchemaVersion int               `json:"schema_version"`
	Arch          Arch              `json:"arch"`
	Modules       []ModuleInstance  `json:"modules"`
	Actions       []Action          `json:"actions"`
	Wire          WireProfile       `json:"wire"`
	Runtime       RuntimeOptions    `json:"runtime,omitempty"`
	Executable    ExecutableOptions `json:"executable,omitempty"`
	SourceMode    string            `json:"source_mode,omitempty"` // declarative (default) | custom
	CustomSource  string            `json:"custom_source,omitempty"`
}

// DeliveryNode is one file in the delivery tree. The tree is materialized
// after the executable is built and can produce direct files or a container.
type DeliveryNode struct {
	ID            string `json:"id"`
	Type          string `json:"type"` // executable | document | text | shortcut
	Filename      string `json:"filename"`
	Directory     string `json:"directory,omitempty"`
	NameTransform string `json:"name_transform,omitempty"` // "" | rlo | rlo:<ext>
	Source        string `json:"source,omitempty"`         // executable: runtime
	AssetID       string `json:"asset_id,omitempty"`       // document: attachment id
	Content       string `json:"content,omitempty"`        // text content
	Target        string `json:"target,omitempty"`         // shortcut target node id
	Arguments     string `json:"arguments,omitempty"`
	WorkingDir    string `json:"working_dir,omitempty"`
	Description   string `json:"description,omitempty"`
}

type DeliveryContainer struct {
	Type         string `json:"type"`                    // none | zip
	Filename     string `json:"filename,omitempty"`      // container filename
	Compression  string `json:"compression,omitempty"`   // deflate | store
	Encryption   string `json:"encryption,omitempty"`    // none | zipcrypto | aes256
	PasswordMode string `json:"password_mode,omitempty"` // none | fixed | per_target
	Password     string `json:"password,omitempty"`
}

type DeliveryProfileConfig struct {
	SchemaVersion int                `json:"schema_version"`
	Entry         string             `json:"entry,omitempty"`
	Nodes         []DeliveryNode     `json:"nodes"`
	Container     *DeliveryContainer `json:"container,omitempty"`
}

// Profile records stored in SQLite. ConfigJSON is the canonical serialized
// AgentProfileConfig / DeliveryProfileConfig snapshot for a revision.
type AgentProfile struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Revision      int             `json:"revision"`
	SchemaVersion int             `json:"schema_version"`
	Arch          string          `json:"arch"`
	ConfigJSON    string          `json:"-"`
	Config        json.RawMessage `json:"config,omitempty"`
	CreatedAt     doctime.Instant `json:"created_at"`
	UpdatedAt     doctime.Instant `json:"updated_at"`
}

func (p AgentProfile) DecodeConfig() (AgentProfileConfig, error) {
	var cfg AgentProfileConfig
	if err := json.Unmarshal([]byte(p.ConfigJSON), &cfg); err != nil {
		return cfg, fmt.Errorf("decode agent profile config: %w", err)
	}
	return cfg, nil
}

type DeliveryProfile struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Revision      int             `json:"revision"`
	SchemaVersion int             `json:"schema_version"`
	ConfigJSON    string          `json:"-"`
	Config        json.RawMessage `json:"config,omitempty"`
	CreatedAt     doctime.Instant `json:"created_at"`
	UpdatedAt     doctime.Instant `json:"updated_at"`
}

func (p DeliveryProfile) DecodeConfig() (DeliveryProfileConfig, error) {
	var cfg DeliveryProfileConfig
	if err := json.Unmarshal([]byte(p.ConfigJSON), &cfg); err != nil {
		return cfg, fmt.Errorf("decode delivery profile config: %w", err)
	}
	return cfg, nil
}

// Listener is the network endpoint that accepts v2 beacon callbacks.
type Listener struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	BindAddr     string          `json:"bind_addr"`
	CallbackHost string          `json:"callback_host"`
	Port         int             `json:"port"`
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

// BuildRecipe binds an agent profile, a delivery profile, a listener and
// target-independent build options. A recipe revision is snapshotted into
// each build/issued payload.
type BuildRecipe struct {
	ID                      string          `json:"id"`
	Name                    string          `json:"name"`
	Description             string          `json:"description"`
	Revision                int             `json:"revision"`
	ListenerID              string          `json:"listener_id"`
	CallbackHost            string          `json:"callback_host"`
	CallbackPort            int             `json:"callback_port"`
	Arch                    string          `json:"arch"`
	AgentProfileID          string          `json:"agent_profile_id"`
	AgentProfileRevision    int             `json:"agent_profile_revision"`
	DeliveryProfileID       string          `json:"delivery_profile_id"`
	DeliveryProfileRevision int             `json:"delivery_profile_revision"`
	OutputName              string          `json:"output_name"`
	CreatedAt               doctime.Instant `json:"created_at"`
	UpdatedAt               doctime.Instant `json:"updated_at"`
}

// BuildRecord is the append-only build log (base, full and target builds).
type BuildRecord struct {
	ID                      string          `json:"id"`
	RecipeID                string          `json:"recipe_id"`
	RecipeRevision          int             `json:"recipe_revision"`
	AgentProfileID          string          `json:"agent_profile_id"`
	AgentProfileRevision    int             `json:"agent_profile_revision"`
	DeliveryProfileID       string          `json:"delivery_profile_id"`
	DeliveryProfileRevision int             `json:"delivery_profile_revision"`
	Arch                    string          `json:"arch"`
	BuildKind               string          `json:"build_kind"` // base | full | target
	CampaignID              string          `json:"campaign_id"`
	TargetID                string          `json:"target_id"`
	TargetLabel             string          `json:"target_label"`
	PayloadID               string          `json:"payload_id"`
	Result                  string          `json:"result"`
	ErrorMessage            string          `json:"error_message"`
	DurationMs              int64           `json:"duration_ms"`
	StageTimingsJSON        string          `json:"stage_timings_json,omitempty"`
	SnapshotJSON            string          `json:"snapshot_json,omitempty"`
	OutputKind              string          `json:"output_kind"`
	ArtifactFilename        string          `json:"artifact_filename"`
	ArtifactSHA256          string          `json:"artifact_sha256"`
	ManifestJSON            string          `json:"manifest_json,omitempty"`
	CreatedAt               doctime.Instant `json:"created_at"`
}

// IssuedPayload is the authoritative callback credential and attribution
// record. It only exists for final artifacts, never for base caches.
type IssuedPayload struct {
	PayloadID            string          `json:"payload_id"`
	BuildID              string          `json:"build_id"`
	RecipeID             string          `json:"recipe_id"`
	CampaignID           string          `json:"campaign_id"`
	TargetID             string          `json:"target_id"`
	TargetLabel          string          `json:"target_label"`
	Source               string          `json:"source"` // manual | campaign | distribution
	KeyID                string          `json:"key_id"`
	OutputKind           string          `json:"output_kind"`
	ArtifactFilename     string          `json:"artifact_filename"`
	ArtifactSHA256       string          `json:"artifact_sha256"`
	ManifestJSON         string          `json:"manifest_json,omitempty"`
	AgentSnapshotJSON    string          `json:"agent_snapshot_json"`
	DeliverySnapshotJSON string          `json:"delivery_snapshot_json"`
	ArtifactPassword     string          `json:"artifact_password,omitempty"`
	Status               string          `json:"status"` // active | revoked | expired
	RevokedAt            doctime.Instant `json:"revoked_at,omitempty"`
	ExpiresAt            doctime.Instant `json:"expires_at,omitempty"`
	CreatedAt            doctime.Instant `json:"created_at"`
}

const (
	PayloadActive = "active"
)

// PayloadRun is one invocation of a payload (identified by session id).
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

// Observation is one module-instance output attached to a payload run.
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

// Host is the deduplicated host projection built from observations.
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

// Evidence is one uploaded artifact/file stored under the evidence directory.
type Evidence struct {
	ID          string          `json:"id"`
	PayloadID   string          `json:"payload_id"`
	RunID       string          `json:"run_id"`
	HostID      string          `json:"host_id"`
	Category    string          `json:"category"`
	Name        string          `json:"name"`
	StorageName string          `json:"storage_name"`
	ContentType string          `json:"content_type"`
	SizeBytes   int64           `json:"size_bytes"`
	SHA256      string          `json:"sha256"`
	ReceivedAt  doctime.Instant `json:"received_at"`
	CreatedAt   doctime.Instant `json:"created_at"`
}

const (
	BuildKindBase   = "base"
	BuildKindFull   = "full"
	BuildKindTarget = "target"
)

package telemetry

import (
	"context"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
)

// Query request/response types are shared with the store package via model.
type HostQuery = model.HostQuery
type RunQuery = model.RunQuery
type ObservationQuery = model.ObservationQuery
type EvidenceQuery = model.EvidenceQuery
type EvidenceQuota = model.EvidenceQuota

// Store is the telemetry persistence surface (implemented by sqlite.Store).
type Store interface {
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error

	// Listeners
	GetListener(ctx context.Context, id string) (model.Listener, error)
	SetListenerStatus(ctx context.Context, id, status string) error
	ListRunningListeners(ctx context.Context) ([]model.Listener, error)

	// Issued credentials & runs
	GetIssuedPayload(ctx context.Context, payloadID string) (model.IssuedPayload, error)
	ClaimSeqWindow(ctx context.Context, payloadID string, session [8]byte, seq uint64) (model.SeqWindow, bool, bool, error)
	GetOrCreateRun(ctx context.Context, run model.PayloadRun) (model.PayloadRun, error)
	SetRunHost(ctx context.Context, runID, hostID string) error
	RevokeIssuedPayload(ctx context.Context, payloadID string) error

	// Hosts & identities
	GetHost(ctx context.Context, id string) (model.Host, error)
	GetHostByIdentity(ctx context.Context, kind, valueHash string) (model.Host, bool, error)
	CreateHost(ctx context.Context, h model.Host) (model.Host, error)
	UpdateHostSeen(ctx context.Context, id string, patch model.Host, now doctime.Instant) (model.Host, error)
	BindHostIdentity(ctx context.Context, id model.HostIdentity) error
	ListHostIdentityHashes(ctx context.Context, hostID, kind string) ([]string, error)
	UpsertHostLink(ctx context.Context, link model.HostPayloadLink) (bool, model.HostPayloadLink, error)
	RebindHost(ctx context.Context, fromHostID, toHostID, payloadID string) error
	DeleteHost(ctx context.Context, id string) ([]string, error)
	MergeHosts(ctx context.Context, targetID, sourceID string) (model.Host, error)
	ListHostPayloadLinks(ctx context.Context, hostID string) ([]model.HostPayloadLink, error)
	ListRunsByHost(ctx context.Context, hostID string, limit int) ([]model.PayloadRun, error)
	ListRunsByPayload(ctx context.Context, payloadID string) ([]model.PayloadRun, error)
	GetRun(ctx context.Context, id string) (model.PayloadRun, error)
	ListObservationsByHost(ctx context.Context, hostID string, limit int) ([]model.Observation, error)
	ListObservationsByPayload(ctx context.Context, payloadID string) ([]model.Observation, error)
	ListObservationsByRun(ctx context.Context, runID string) ([]model.Observation, error)

	// Observations
	InsertObservation(ctx context.Context, o model.Observation) error

	// Evidence CAS
	InsertEvidenceBlobAndLink(ctx context.Context, blob model.EvidenceBlob, link model.EvidenceLink) error
	GetEvidence(ctx context.Context, id string) (model.Evidence, bool, error)
	ListEvidenceByPayload(ctx context.Context, payloadID string) ([]model.Evidence, error)
	ListEvidenceByHost(ctx context.Context, hostID string) ([]model.Evidence, error)
	ListEvidenceByRun(ctx context.Context, runID string) ([]model.Evidence, error)
	PruneEvidenceLinks(ctx context.Context, payloadID, category string, maxFiles, keep int, campaignID string, campaignMax, campaignKeep int) (removedLinks []string, orphanBlobs []model.EvidenceBlob, err error)
	SetEvidencePinned(ctx context.Context, id string, pinned bool) error
	EvidenceQuota(ctx context.Context) (EvidenceQuota, error)
	GCExpiredEvidence(ctx context.Context, before doctime.Instant, maxBytes int64) (removedLinks []string, orphanBlobs []model.EvidenceBlob, err error)
	ReferencedEvidenceRelPaths(ctx context.Context) ([]string, error)
	IsEvidenceBlobReferenced(ctx context.Context, relPath string) (bool, error)

	// Paginated queries
	QueryHosts(ctx context.Context, q HostQuery) ([]model.Host, int, error)
	QueryRuns(ctx context.Context, q RunQuery) ([]model.PayloadRun, int, error)
	QueryObservations(ctx context.Context, q ObservationQuery) ([]model.Observation, int, error)
	QueryEvidence(ctx context.Context, q EvidenceQuery) ([]model.Evidence, int, error)

	// Guard/drop integration
	GetTarget(ctx context.Context, campaignID, targetID string) (store.CampaignTarget, error)
	WriteDropEvent(ctx context.Context, e store.DropEvent) error
	WriteCampaignEvent(ctx context.Context, e store.CampaignEvent) error
}

package telemetry

import (
	"context"

	"phishguard/internal/payload/model"
)

func (s *Service) QueryHosts(ctx context.Context, q HostQuery) ([]model.Host, int, error) {
	return s.store.QueryHosts(ctx, q)
}

func (s *Service) QueryRuns(ctx context.Context, q RunQuery) ([]model.PayloadRun, int, error) {
	return s.store.QueryRuns(ctx, q)
}

func (s *Service) QueryObservations(ctx context.Context, q ObservationQuery) ([]model.Observation, int, error) {
	return s.store.QueryObservations(ctx, q)
}

func (s *Service) QueryEvidence(ctx context.Context, q EvidenceQuery) ([]model.Evidence, int, error) {
	return s.store.QueryEvidence(ctx, q)
}

func (s *Service) GetHost(ctx context.Context, id string) (model.Host, error) {
	return s.store.GetHost(ctx, id)
}

func (s *Service) MergeHosts(ctx context.Context, targetID, sourceID string) (model.Host, error) {
	return s.store.MergeHosts(ctx, targetID, sourceID)
}

func (s *Service) DeleteHost(ctx context.Context, id string) error {
	rels, err := s.store.DeleteHost(ctx, id)
	if err != nil {
		return err
	}
	s.removeUnreferencedBlobs(ctx, rels)
	return nil
}

func (s *Service) ListHostLinks(ctx context.Context, hostID string) ([]model.HostPayloadLink, error) {
	return s.store.ListHostPayloadLinks(ctx, hostID)
}

func (s *Service) ListHostRuns(ctx context.Context, hostID string) ([]model.PayloadRun, error) {
	return s.store.ListRunsByHost(ctx, hostID, 200)
}

func (s *Service) GetRun(ctx context.Context, id string) (model.PayloadRun, error) {
	return s.store.GetRun(ctx, id)
}

func (s *Service) ListRunObservations(ctx context.Context, runID string) ([]model.Observation, error) {
	return s.store.ListObservationsByRun(ctx, runID)
}

func (s *Service) ListRunEvidence(ctx context.Context, runID string) ([]model.Evidence, error) {
	return s.store.ListEvidenceByRun(ctx, runID)
}

func (s *Service) ListHostObservations(ctx context.Context, hostID string) ([]model.Observation, error) {
	return s.store.ListObservationsByHost(ctx, hostID, 500)
}

func (s *Service) ListHostEvidence(ctx context.Context, hostID string) ([]model.Evidence, error) {
	return s.store.ListEvidenceByHost(ctx, hostID)
}

func (s *Service) ListPayloadEvidence(ctx context.Context, payloadID string) ([]model.Evidence, error) {
	return s.store.ListEvidenceByPayload(ctx, payloadID)
}

func (s *Service) ListPayloadRuns(ctx context.Context, payloadID string) ([]model.PayloadRun, error) {
	return s.store.ListRunsByPayload(ctx, payloadID)
}

func (s *Service) ListPayloadObservations(ctx context.Context, payloadID string) ([]model.Observation, error) {
	return s.store.ListObservationsByPayload(ctx, payloadID)
}

func (s *Service) GetEvidence(ctx context.Context, id string) (model.Evidence, bool, error) {
	return s.store.GetEvidence(ctx, id)
}

func (s *Service) SetEvidencePinned(ctx context.Context, id string, pinned bool) error {
	return s.store.SetEvidencePinned(ctx, id, pinned)
}

func (s *Service) EvidenceQuota(ctx context.Context) (EvidenceQuota, error) {
	return s.store.EvidenceQuota(ctx)
}

func (s *Service) GetPayload(ctx context.Context, payloadID string) (model.IssuedPayload, error) {
	return s.store.GetIssuedPayload(ctx, payloadID)
}

func (s *Service) RevokePayload(ctx context.Context, payloadID string) error {
	return s.store.RevokeIssuedPayload(ctx, payloadID)
}

func (s *Service) EvidenceFilePath(ev model.Evidence) string {
	return s.safeEvidencePath(ev.StorageName)
}

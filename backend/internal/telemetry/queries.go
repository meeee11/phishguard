package telemetry

import (
	"context"

	"phishguard/internal/payload/model"
)

func (s *Service) DeleteHost(ctx context.Context, id string) error {
	rels, err := s.store.DeleteHost(ctx, id)
	if err != nil {
		return err
	}
	s.removeUnreferencedBlobs(ctx, rels)
	return nil
}

func (s *Service) EvidenceFilePath(ev model.Evidence) string {
	return s.safeEvidencePath(ev.StorageName)
}

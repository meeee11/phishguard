package dropevent

import (
	"context"

	"phishguard/internal/logutil"
	"phishguard/internal/store"
)

type Store interface {
	GetTarget(ctx context.Context, campaignID, targetID string) (store.CampaignTarget, error)
	WriteDropEvent(ctx context.Context, e store.DropEvent) error
}

type Recorder struct{ store Store }

func New(st Store) *Recorder { return &Recorder{store: st} }

func (r *Recorder) EmailBlocked(ctx context.Context, blocklist func(email string) bool, campaignID, targetID, channel, detail string) (bool, string) {
	if r == nil || r.store == nil || blocklist == nil || campaignID == "" || targetID == "" {
		return false, ""
	}
	target, err := r.store.GetTarget(ctx, campaignID, targetID)
	if err != nil {
		return false, ""
	}
	if !blocklist(target.Email) {
		return false, target.Email
	}
	r.Record(ctx, store.DropEvent{
		Kind: store.DropEmailBlocked, CampaignID: campaignID, TargetID: targetID,
		Email: target.Email, Channel: channel, Detail: detail,
	})
	return true, target.Email
}

func (r *Recorder) Record(ctx context.Context, ev store.DropEvent) {
	if r == nil || r.store == nil {
		return
	}
	if err := r.store.WriteDropEvent(ctx, ev); err != nil {
		logutil.Warnf("dropevent: record drop event: %v", err)
	}
}

func (r *Recorder) TargetEmail(ctx context.Context, campaignID, targetID string) string {
	if r == nil || r.store == nil {
		return ""
	}
	target, err := r.store.GetTarget(ctx, campaignID, targetID)
	if err != nil {
		return ""
	}
	return target.Email
}

package sqlite

import (
	"context"
	"fmt"
	"time"

	"phishguard/internal/doctime"
	domainnotification "phishguard/internal/domain/notification"
	"phishguard/internal/util"
)

type (
	Notification      = domainnotification.Notification
	NotificationStats = domainnotification.NotificationStats
)

func (s *Store) CreateNotification(ctx context.Context, n Notification) (Notification, error) {
	if !domainnotification.ValidLevel(n.Level) {
		n.Level = domainnotification.LevelInfo
	}
	if err := ensureID(&n.ID); err != nil {
		return Notification{}, fmt.Errorf("generate notification id: %w", err)
	}
	if !n.CreatedAt.Valid() {
		n.CreatedAt = doctime.Now()
	}
	return execRet(ctx, s.executor(ctx), n, "create notification",
		`INSERT INTO notifications (id, level, type, title, body, link, campaign_id, read, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.Level, n.Type, n.Title, n.Body, n.Link, n.CampaignID, boolToInt(n.Read), n.CreatedAt)
}
func (s *Store) ListNotifications(ctx context.Context, page, pageSize int, unreadOnly bool, types []string) ([]Notification, int, error) {
	var w whereBuilder
	if unreadOnly {
		w.add(`read = 0`)
	}
	w.in("type", types)
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM notifications`+where,
		`SELECT id, level, type, title, body, link, campaign_id, read, created_at FROM notifications`+where+` ORDER BY created_at DESC, rowid DESC`,
		w.args, page, pageSize, func(r rowScanner) (Notification, error) {
			var n Notification
			var read int
			err := r.Scan(&n.ID, &n.Level, &n.Type, &n.Title, &n.Body, &n.Link, &n.CampaignID, &read, &n.CreatedAt)
			n.Read = read != 0
			return n, err
		})
}
func (s *Store) CountNotificationStats(ctx context.Context) (NotificationStats, error) {
	var stats NotificationStats
	now := util.Now()
	midnight := doctime.New(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN read = 0 THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN level IN ('warning', 'critical') THEN 1 ELSE 0 END), 0) FROM notifications`,
		midnight).Scan(&stats.Total, &stats.Unread, &stats.Today, &stats.Abnormal)
	return stats, err
}
func (s *Store) CountUnreadNotifications(ctx context.Context) (int, error) {
	return queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM notifications WHERE read = 0`)
}
func (s *Store) MarkNotificationRead(ctx context.Context, id string) error {
	return wrapErr("mark notification read", execMustAffect(ctx, s.executor(ctx), `UPDATE notifications SET read = 1 WHERE id = ?`, id))
}
func (s *Store) MarkAllNotificationsRead(ctx context.Context) error {
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE notifications SET read = 1 WHERE read = 0`)
	return err
}
func (s *Store) DeleteNotification(ctx context.Context, id string) error {
	return wrapErr("delete notification", deleteByID(ctx, s.executor(ctx), "notifications", id))
}
func (s *Store) DeleteReadNotifications(ctx context.Context) (int, error) {
	n, err := execAffected(ctx, s.executor(ctx), `DELETE FROM notifications WHERE read = 1`)
	return int(n), wrapErr("delete read notifications", err)
}
func (s *Store) PruneStaleNotifications(ctx context.Context, before doctime.Instant, limit int) (int64, error) {
	n, err := execAffected(ctx, s.executor(ctx), `DELETE FROM notifications WHERE id IN (SELECT id FROM notifications WHERE read = 1 AND created_at < ? LIMIT ?)`, before, limit)
	return n, wrapErr("prune stale notifications", err)
}
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

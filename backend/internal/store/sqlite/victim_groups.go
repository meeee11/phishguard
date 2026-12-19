package sqlite

import (
	"context"

	"fishtool/internal/doctime"
	domainbeacon "fishtool/internal/domain/beacon"
	"fishtool/internal/util"
)

type VictimTagGroup = domainbeacon.VictimTagGroup

const victimTagExpr = `COALESCE(NULLIF(ct.address,''), bv.hostname)`

func (s *Store) ListVictimTagGroups(ctx context.Context, search, activity string, page, pageSize int) ([]VictimTagGroup, int, error) {
	now := util.Now()
	base := `SELECT bv.*, ` + victimTagExpr + ` AS tag, ` + victimLastSeenExpr + ` AS ls FROM beacon_victims bv LEFT JOIN campaign_targets ct ON ct.id = bv.target_id`
	where, args := victimFilterSQL("", search)
	activeCut, offCut := doctime.New(now.Add(-victimActiveWindow)), doctime.New(now.Add(-victimOfflineWindow))
	having, hargs := "", []any{}
	switch activity {
	case "active":
		having, hargs = ` HAVING MAX(ls) >= ?`, []any{activeCut}
	case "offline":
		having, hargs = ` HAVING MAX(ls) >= ? AND MAX(ls) < ?`, []any{offCut, activeCut}
	case "history":
		having, hargs = ` HAVING MAX(ls) < ?`, []any{offCut}
	}
	sub := ` FROM (` + base + where + `) GROUP BY tag` + having
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM (SELECT tag`+sub+`)`,
		`SELECT tag, COUNT(*) AS runs, MIN(first_seen_at) AS first_seen, MAX(ls) AS last_seen`+sub+` ORDER BY last_seen DESC, tag ASC`,
		append(append([]any{}, args...), hargs...), page, pageSize, func(r rowScanner) (VictimTagGroup, error) {
			var g VictimTagGroup
			return g, r.Scan(&g.Tag, &g.Runs, &g.FirstSeen, &g.LastSeen)
		})
}
func (s *Store) ListVictimsByTag(ctx context.Context, tag string, page, pageSize int) ([]BeaconVictim, int, error) {
	whereSQL := ` WHERE ` + victimTagExpr + ` = ?`
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*)`+victimFromSQL+whereSQL,
		victimSelectColumns+victimFromSQL+whereSQL+` ORDER BY bv.last_seen_at DESC, bv.rowid DESC`, []any{tag}, page, pageSize, scanVictim)
}

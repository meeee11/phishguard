package sqlite

import (
	"context"

	"fishtool/internal/doctime"
	domainexetools "fishtool/internal/domain/exetools"
	"fishtool/internal/secret"
)

type PostProcessProfile = domainexetools.PostProcessProfile

const profileCols = `id, name, template, config, created_at, updated_at`

func scanProfile(r rowScanner) (PostProcessProfile, error) {
	var p PostProcessProfile
	return p, r.Scan(&p.ID, &p.Name, &p.Template, &p.Config, &p.CreatedAt, &p.UpdatedAt)
}
func (s *Store) ListProfiles(ctx context.Context, template string, page, pageSize int) ([]PostProcessProfile, int, error) {
	var w whereBuilder
	w.eq("template", template)
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM post_process_profiles`+where,
		`SELECT `+profileCols+` FROM post_process_profiles`+where+` ORDER BY created_at DESC, rowid DESC`, w.args, page, pageSize, scanProfile)
}
func (s *Store) SearchPostProcessProfiles(ctx context.Context, search string, limit int) ([]PostProcessProfile, error) {
	return searchLike(ctx, s.reader(ctx), "post_process_profiles", profileCols, `updated_at DESC, rowid DESC`, search, []string{"name", "template"}, limit, scanProfile)
}
func (s *Store) GetProfile(ctx context.Context, id string) (PostProcessProfile, error) {
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+profileCols+` FROM post_process_profiles WHERE id = ?`, []any{id}, scanProfile)
	return p, wrapErr("get profile", err)
}
func (s *Store) CreateProfile(ctx context.Context, p PostProcessProfile) (PostProcessProfile, error) {
	id, err := secret.Token(128)
	if err != nil {
		return p, err
	}
	now := doctime.Now()
	p.ID, p.CreatedAt, p.UpdatedAt = id, now, now
	return execRet(ctx, s.executor(ctx), p, "create profile", `INSERT INTO post_process_profiles (`+profileCols+`) VALUES (?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Template, p.Config, p.CreatedAt, p.UpdatedAt)
}
func (s *Store) UpdateProfile(ctx context.Context, p PostProcessProfile) (PostProcessProfile, error) {
	p.UpdatedAt = doctime.Now()
	return execMustRet(ctx, s.executor(ctx), p, "update profile", `UPDATE post_process_profiles SET name=?, template=?, config=?, updated_at=? WHERE id=?`,
		p.Name, p.Template, p.Config, p.UpdatedAt, p.ID)
}
func (s *Store) DeleteProfile(ctx context.Context, id string) error {
	return wrapErr("delete profile", deleteByID(ctx, s.executor(ctx), "post_process_profiles", id))
}

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"phishguard/internal/attachmentfile"
	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/secret"
)

type SiteAsset = domainsite.SiteAsset

const siteAssetCols = `id, site_id, name, content_type, size_bytes, sha256, storage_name, created_at`

func scanAsset(r rowScanner) (SiteAsset, error) {
	var a SiteAsset
	return a, r.Scan(&a.ID, &a.SiteID, &a.Name, &a.ContentType, &a.SizeBytes, &a.SHA256, &a.StorageName, &a.CreatedAt)
}
func (s *Store) UpsertSiteAsset(ctx context.Context, a SiteAsset) (stored SiteAsset, previousStorageName string, err error) {
	if a.Name = strings.TrimSpace(a.Name); !domainsite.ValidAssetName(a.Name) {
		return SiteAsset{}, "", fmt.Errorf("invalid asset name %q", a.Name)
	}
	if !attachmentfile.IsSafeStorageName(a.StorageName) {
		return SiteAsset{}, "", fmt.Errorf("invalid asset storage name")
	}
	now := doctime.Now()
	err = RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		var existing SiteAsset
		qerr := exec.QueryRowContext(ctx, `SELECT id, storage_name FROM site_assets WHERE site_id = ? AND name = ?`, a.SiteID, a.Name).Scan(&existing.ID, &existing.StorageName)
		switch {
		case errors.Is(qerr, sql.ErrNoRows):
			id, gerr := secret.Token(128)
			if gerr != nil {
				return fmt.Errorf("generate asset id: %w", gerr)
			}
			if err := execOp(ctx, exec, "insert asset", `INSERT INTO site_assets (`+siteAssetCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				id, a.SiteID, a.Name, a.ContentType, a.SizeBytes, a.SHA256, a.StorageName, now); err != nil {
				return err
			}
			a.ID, a.CreatedAt = id, now
			return nil
		case qerr != nil:
			return fmt.Errorf("upsert asset: %w", qerr)
		default:
			if err := execMustAffect(ctx, exec, `UPDATE site_assets SET content_type = ?, size_bytes = ?, sha256 = ?, storage_name = ? WHERE id = ?`,
				a.ContentType, a.SizeBytes, a.SHA256, a.StorageName, existing.ID); err != nil {
				return wrapErr("update asset", err)
			}
			a.ID, a.CreatedAt, previousStorageName = existing.ID, doctime.Instant{}, existing.StorageName
			return nil
		}
	})
	if err != nil {
		return SiteAsset{}, "", err
	}
	return a, previousStorageName, nil
}
func (s *Store) ListSiteAssets(ctx context.Context, siteID string) ([]SiteAsset, error) {
	list, err := queryAll(ctx, s.reader(ctx), `SELECT `+siteAssetCols+` FROM site_assets WHERE site_id = ? ORDER BY name`, []any{siteID}, scanAsset)
	return list, wrapErr("list assets", err)
}
func (s *Store) SetSiteFavicon(ctx context.Context, siteID, assetName string) error {
	if assetName = strings.TrimPrefix(strings.TrimSpace(assetName), "/"); assetName == "" {
		return execOp(ctx, s.executor(ctx), "clear site favicon", `UPDATE site_services SET favicon_asset_id = '' WHERE id = ?`, siteID)
	}
	if !domainsite.ValidAssetName(assetName) {
		return ErrNotFound
	}
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		assetID, err := queryScalar[string](ctx, exec, `SELECT id FROM site_assets WHERE site_id = ? AND name = ?`, siteID, assetName)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("set site favicon: %w", err)
		}
		return wrapErr("set site favicon", execMustAffect(ctx, exec, `UPDATE site_services SET favicon_asset_id = ? WHERE id = ?`, assetID, siteID))
	})
}
func (s *Store) SiteFaviconAsset(ctx context.Context, siteID string) (SiteAsset, error) {
	return getOne(ctx, s.reader(ctx), `SELECT a.id, a.site_id, a.name, a.content_type, a.size_bytes, a.sha256, a.storage_name, a.created_at FROM site_services ss JOIN site_assets a ON a.id = ss.favicon_asset_id AND a.site_id = ss.id WHERE ss.id = ?`, []any{siteID}, scanAsset)
}
func (s *Store) GetSiteAssetByName(ctx context.Context, siteID, name string) (SiteAsset, error) {
	return getOne(ctx, s.reader(ctx), `SELECT `+siteAssetCols+` FROM site_assets WHERE site_id = ? AND name = ?`, []any{siteID, strings.TrimPrefix(name, "/")}, scanAsset)
}
func (s *Store) DeleteSiteAsset(ctx context.Context, siteID, id string) (string, error) {
	var storageName string
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		var qerr error
		if storageName, qerr = queryScalar[string](ctx, exec, `SELECT storage_name FROM site_assets WHERE site_id = ? AND id = ?`, siteID, id); errors.Is(qerr, sql.ErrNoRows) {
			return ErrNotFound
		} else if qerr != nil {
			return fmt.Errorf("delete asset: %w", qerr)
		}
		if err := execOp(ctx, exec, "delete asset", `DELETE FROM site_assets WHERE id = ?`, id); err != nil {
			return err
		}
		return execOp(ctx, exec, "clear favicon pointer", `UPDATE site_services SET favicon_asset_id = '' WHERE favicon_asset_id = ?`, id)
	})
	if err != nil {
		return "", err
	}
	return storageName, nil
}

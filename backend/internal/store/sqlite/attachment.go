package sqlite

import (
	"context"
	"strings"

	"phishguard/internal/doctime"
	domainattachment "phishguard/internal/domain/attachment"
)

type Attachment = domainattachment.Attachment

const attachmentCols = `id, name, content_type, storage_name, size_bytes, sha256, created_at`

func scanAttachment(r rowScanner) (Attachment, error) {
	var a Attachment
	if err := r.Scan(&a.ID, &a.Name, &a.ContentType, &a.StorageName, &a.SizeBytes, &a.SHA256, &a.CreatedAt); err != nil {
		return a, err
	}
	return a, nil
}
func (s *Store) ListAttachments(ctx context.Context, search string, page, pageSize int) ([]Attachment, int, error) {
	return listLikePage(ctx, s.reader(ctx), "attachments", attachmentCols, `created_at DESC, rowid DESC`, strings.TrimSpace(search), []string{"name", "content_type", "sha256"}, page, pageSize, scanAttachment)
}
func (s *Store) SearchAttachments(ctx context.Context, search string, limit int) ([]Attachment, error) {
	items, err := searchLike(ctx, s.reader(ctx), "attachments", attachmentCols, `created_at DESC, rowid DESC`, search, []string{"name"}, limit, scanAttachment)
	return items, wrapErr("search attachments", err)
}
func (s *Store) GetAttachment(ctx context.Context, id string) (Attachment, error) {
	item, err := getOne(ctx, s.reader(ctx), `SELECT `+attachmentCols+` FROM attachments WHERE id=?`, []any{id}, scanAttachment)
	return item, wrapErr("get attachment", err)
}
func (s *Store) CreateAttachment(ctx context.Context, item Attachment) (Attachment, error) {
	if err := ensureID(&item.ID); err != nil {
		return item, wrapErr("generate attachment id", err)
	}
	if !item.CreatedAt.Valid() {
		item.CreatedAt = doctime.Now()
	}
	return execRet(ctx, s.executor(ctx), item, "create attachment", `INSERT INTO attachments (`+attachmentCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.Name, item.ContentType, item.StorageName, item.SizeBytes, item.SHA256, item.CreatedAt)
}
func (s *Store) DeleteAttachment(ctx context.Context, id string) error {
	return wrapErr("delete attachment", deleteByID(ctx, s.executor(ctx), "attachments", id))
}

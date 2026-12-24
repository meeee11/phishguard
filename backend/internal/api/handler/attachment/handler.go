package attachment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	"fishtool/internal/logutil"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

const MaxAttachmentBytes int64 = 25 << 20

type Handler struct {
	store      store.Store
	storageDir string
	audit      shared.AuditFn
	fileMu     sync.RWMutex
}

func New(st store.Store, storageDir string, audit shared.AuditFn) *Handler {
	h := &Handler{store: st, storageDir: storageDir, audit: audit}
	h.sweepTombstones(storageDir)
	return h
}

func (h *Handler) sweepTombstones(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".deleting") {
			_ = os.Remove(filepath.Join(dir, ent.Name()))
		}
	}
}
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.store.ListAttachments(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, items, total, page, pageSize, err, "attachment.query_failed")
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	if item, ok := crud.GetByID(w, r, r.PathValue("id"), h.store.GetAttachment, "attachment.not_found", ""); ok {
		response.WriteJSON(w, http.StatusOK, item)
	}
}

func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		if h.store == nil {
			crud.Fail(apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxAttachmentBytes+(1<<20))
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				crud.Fail(apperr.NewValidationKey(msg.M("attachment.too_large", nil)))
			}
			crud.Fail(apperr.NewValidationKey(msg.M("attachment.invalid_upload", nil)).WithCause(err))
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			crud.Fail(apperr.NewValidationKey(msg.M("attachment.select_file", nil)).WithCause(err))
		}
		defer file.Close()
		name := sanitizeFilename(header.Filename)
		crud.ReqVal(name != "", "attachment.invalid_name")
		storageDir := h.storageDir
		crud.CheckInt(os.MkdirAll(storageDir, 0700), "mkdir failed")
		id, err := secret.Token(128)
		crud.CheckInt(err, "id failed")
		temp, err := os.CreateTemp(storageDir, ".upload-*")
		crud.CheckInt(err, "temp create failed")
		tempPath := temp.Name()
		defer func() { _ = temp.Close(); _ = os.Remove(tempPath) }()
		crud.CheckInt(temp.Chmod(0600), "chmod failed")
		hash := sha256.New()
		size, err := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(file, MaxAttachmentBytes+1))
		crud.CheckInt(err, "save failed")
		crud.ReqVal(size <= MaxAttachmentBytes, "attachment.too_large")
		crud.CheckInt(temp.Sync(), "sync failed")
		_, err = temp.Seek(0, io.SeekStart)
		crud.CheckInt(err, "sniff failed")
		sniff := make([]byte, 512)
		n, readErr := temp.Read(sniff)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			crud.CheckInt(readErr, "sniff failed")
		}
		contentType := http.DetectContentType(sniff[:n])
		crud.CheckInt(temp.Close(), "temp close failed")
		finalPath := filepath.Join(storageDir, id)
		crud.CheckInt(os.Rename(tempPath, finalPath), "commit failed")
		created, err := h.store.CreateAttachment(r.Context(), store.Attachment{
			ID: id, Name: name, ContentType: contentType, StorageName: id,
			SizeBytes: size, SHA256: hex.EncodeToString(hash.Sum(nil)),
		})
		if err != nil {
			_ = os.Remove(finalPath)
			crud.CheckInt(err, "save meta failed")
		}
		crud.Audit(h.audit, r, "attachment_uploaded", "attachment", created.ID, auditMetadata(created))
		response.WriteJSON(w, http.StatusCreated, created)
	})
}

func (h *Handler) serveDiskFile(w http.ResponseWriter, r *http.Request, item store.Attachment) {
	h.fileMu.RLock()
	defer h.fileMu.RUnlock()
	storedPath, err := attachmentfile.StoragePath(h.storageDir, item.StorageName)
	crud.CheckInt(err, "invalid path")
	file, err := os.Open(storedPath)
	if errors.Is(err, os.ErrNotExist) {
		crud.Fail(apperr.NewNotFoundKey(msg.M("attachment.file_missing", nil)).WithCause(err))
	}
	crud.CheckInt(err, "open failed")
	defer file.Close()
	info, err := file.Stat()
	crud.CheckInt(err, "stat failed")
	for k, v := range map[string]string{
		"Content-Type": item.ContentType, "Content-Disposition": response.AttachmentFilename(item.Name),
		"Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff",
	} {
		w.Header().Set(k, v)
	}
	http.ServeContent(w, r, item.Name, info.ModTime(), file)
}

func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		item, err := h.store.GetAttachment(r.Context(), r.PathValue("id"))
		item = crud.Lookup("attachment.not_found", "", item, err)
		h.serveDiskFile(w, r, item)
	})
}

type attachmentRefIndex struct {
	agentProfiles    []store.AgentProfile
	deliveryProfiles []store.DeliveryProfile
}

func (h *Handler) loadAttachmentRefIndex(ctx context.Context) (*attachmentRefIndex, error) {
	agentProfiles, _, err := h.store.ListAgentProfiles(ctx, "", 0, 0)
	if err != nil {
		return nil, err
	}
	deliveryProfiles, _, err := h.store.ListDeliveryProfiles(ctx, "", 0, 0)
	if err != nil {
		return nil, err
	}
	// Also include pinned historical profile revisions referenced by saved build recipes
	// so deleting an attachment cannot break a recipe locked to an older revision.
	recipes, _, err := h.store.ListBuildRecipes(ctx, "", 0, 0)
	if err != nil {
		return nil, err
	}
	seenAgentRev := make(map[string]bool, len(agentProfiles))
	for _, p := range agentProfiles {
		seenAgentRev[fmt.Sprintf("%s@%d", p.ID, p.Revision)] = true
	}
	seenDelRev := make(map[string]bool, len(deliveryProfiles))
	for _, p := range deliveryProfiles {
		seenDelRev[fmt.Sprintf("%s@%d", p.ID, p.Revision)] = true
	}
	for _, r := range recipes {
		if r.AgentProfileID != "" && r.AgentProfileRevision > 0 {
			k := fmt.Sprintf("%s@%d", r.AgentProfileID, r.AgentProfileRevision)
			if !seenAgentRev[k] {
				seenAgentRev[k] = true
				if rev, rerr := h.store.GetAgentProfileRevision(ctx, r.AgentProfileID, r.AgentProfileRevision); rerr == nil {
					agentProfiles = append(agentProfiles, rev)
				}
			}
		}
		if r.DeliveryProfileID != "" && r.DeliveryProfileRevision > 0 {
			k := fmt.Sprintf("%s@%d", r.DeliveryProfileID, r.DeliveryProfileRevision)
			if !seenDelRev[k] {
				seenDelRev[k] = true
				if rev, rerr := h.store.GetDeliveryProfileRevision(ctx, r.DeliveryProfileID, r.DeliveryProfileRevision); rerr == nil {
					deliveryProfiles = append(deliveryProfiles, rev)
				}
			}
		}
	}
	return &attachmentRefIndex{agentProfiles: agentProfiles, deliveryProfiles: deliveryProfiles}, nil
}

func (h *Handler) deleteFileAndRow(ctx context.Context, id string, preloaded *attachmentRefIndex, sweep bool) (store.Attachment, *apperr.AppError, error) {
	h.fileMu.Lock()
	defer h.fileMu.Unlock()
	storageDir := h.storageDir
	if sweep {
		h.sweepTombstones(storageDir)
	}

	var (
		item         store.Attachment
		originalPath string
		tombstone    string
		renamed      bool
		conflictErr  *apperr.AppError
	)
	txErr := h.store.RunInTx(ctx, func(txCtx context.Context) error {
		refs, err := h.findAttachmentReferences(txCtx, id, preloaded)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			conflictErr = apperr.NewConflictKey(msg.M("attachment.still_referenced", msg.Params{"refs": strings.Join(refs, "、")}))
			return conflictErr
		}
		loaded, err := h.store.GetAttachment(txCtx, id)
		if err != nil {
			return err
		}
		item = loaded
		if item.StorageName != "" && !strings.HasPrefix(item.StorageName, "virtual-") {
			p, err := attachmentfile.StoragePath(storageDir, item.StorageName)
			if err != nil {
				return err
			}
			originalPath = p
			tombstone = originalPath + ".deleting"
			if err := os.Rename(originalPath, tombstone); err == nil {
				renamed = true
			} else if errors.Is(err, os.ErrNotExist) {
				if _, statErr := os.Stat(tombstone); statErr == nil {
					renamed = true
				}
			} else {
				return err
			}
		}
		if err := h.store.DeleteAttachment(txCtx, id); err != nil {
			return err
		}
		return nil
	})
	if txErr != nil {
		if renamed {
			_ = os.Rename(tombstone, originalPath)
		}
		if conflictErr != nil {
			return item, conflictErr, conflictErr
		}
		return item, lookupErr(txErr), txErr
	}
	if tombstone != "" {
		if err := os.Remove(tombstone); err != nil && !errors.Is(err, os.ErrNotExist) {
			logutil.Warnf("remove attachment tombstone %s: %v", tombstone, err)
		}
	}
	return item, nil, nil
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		item, aerr, _ := h.deleteFileAndRow(r.Context(), id, nil, true)
		if aerr != nil {
			crud.Fail(aerr)
		}
		crud.Audit(h.audit, r, "attachment_deleted", "attachment", id, auditMetadata(item))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	refIdx, err := h.loadAttachmentRefIndex(r.Context())
	if err != nil {
		crud.Internal(w, r, "attachment.query_failed", err)
		return
	}
	h.fileMu.Lock()
	h.sweepTombstones(h.storageDir)
	h.fileMu.Unlock()
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		_, aerr, err := h.deleteFileAndRow(ctx, id, refIdx, false)
		if aerr != nil {
			return aerr
		}
		return err
	}, h.audit, "attachments_batch_deleted", "attachment")
}

func (h *Handler) findAttachmentReferences(ctx context.Context, id string, preloaded *attachmentRefIndex) ([]string, error) {
	seen, refs := map[string]bool{}, []string(nil)
	add := func(label string) {
		if label != "" && !seen[label] {
			seen[label] = true
			refs = append(refs, label)
		}
	}
	names, err := h.store.ListEmailTemplateNamesByAttachment(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		add(i18n.RenderCtx(ctx, msg.M("attachment.ref_email_template", msg.Params{"name": name})))
	}
	var (
		agentProfiles    []store.AgentProfile
		deliveryProfiles []store.DeliveryProfile
	)
	if preloaded != nil {
		agentProfiles, deliveryProfiles = preloaded.agentProfiles, preloaded.deliveryProfiles
	} else {
		idx, lerr := h.loadAttachmentRefIndex(ctx)
		if lerr != nil {
			return nil, lerr
		}
		agentProfiles, deliveryProfiles = idx.agentProfiles, idx.deliveryProfiles
	}
	for _, p := range agentProfiles {
		if jsonContainsString(p.ConfigJSON, id) {
			add(i18n.RenderCtx(ctx, msg.M("attachment.ref_agent_profile", msg.Params{"name": p.Name})))
		}
	}
	for _, p := range deliveryProfiles {
		if jsonContainsString(p.ConfigJSON, id) {
			add(i18n.RenderCtx(ctx, msg.M("attachment.ref_delivery_profile", msg.Params{"name": p.Name})))
		}
	}
	return refs, nil
}

func jsonContainsString(raw, needle string) bool {
	var value any
	return raw != "" && needle != "" && json.Unmarshal([]byte(raw), &value) == nil && containsStringValue(value, needle)
}

func containsStringValue(value any, needle string) bool {
	switch v := value.(type) {
	case string:
		return v == needle
	case []any:
		return slices.ContainsFunc(v, func(c any) bool { return containsStringValue(c, needle) })
	case map[string]any:
		for _, c := range v {
			if containsStringValue(c, needle) {
				return true
			}
		}
	}
	return false
}

func lookupErr(err error) *apperr.AppError {
	if errors.Is(err, store.ErrNotFound) {
		return apperr.NewNotFoundKey(msg.M("attachment.not_found", nil)).WithCause(err)
	}
	return apperr.NewInternal("query failed", err)
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, path.Base(strings.ReplaceAll(name, `\`, "/"))))
	if name == "." || name == ".." || name == "/" || strings.Contains(name, "/") {
		return ""
	}
	if runes := []rune(name); len(runes) > 255 {
		return string(runes[:255])
	}
	return name
}

func auditMetadata(item store.Attachment) string {
	if data, err := json.Marshal(map[string]any{"name": item.Name, "size_bytes": item.SizeBytes, "sha256": item.SHA256}); err == nil {
		return string(data)
	}
	return "{}"
}

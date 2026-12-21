package attachment

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	domainatt "fishtool/internal/domain/attachment"
	"fishtool/internal/logutil"
	"fishtool/internal/secret"
	"fishtool/internal/service/docgen"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

const MaxAttachmentBytes int64 = 25 << 20

type Handler struct {
	store      store.Store
	dirMu      sync.RWMutex
	storageDir string
	audit      shared.AuditFn
	fileMu     sync.Mutex
}

func New(st store.Store, storageDir string, audit shared.AuditFn) *Handler {
	return &Handler{store: st, storageDir: storageDir, audit: audit}
}

func (h *Handler) SetStorageDir(dir string) { h.dirMu.Lock(); h.storageDir = dir; h.dirMu.Unlock() }
func (h *Handler) getStorageDir() string {
	h.dirMu.RLock()
	defer h.dirMu.RUnlock()
	return h.storageDir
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
		storageDir := h.getStorageDir()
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
		kind := strings.TrimSpace(r.FormValue("kind"))
		if kind == "" && (r.FormValue("dynamic") == "1" || strings.EqualFold(r.FormValue("dynamic"), "true")) {
			kind = domainatt.KindDocxTemplate
		}
		if kind == "" {
			kind = domainatt.KindStatic
		}
		var specJSON string
		if kind == domainatt.KindDocxTemplate {
			crud.ReqVal(strings.HasSuffix(strings.ToLower(name), ".docx"), "attachment.invalid_upload")
			_, err = temp.Seek(0, io.SeekStart)
			crud.CheckInt(err, "seek failed")
			rawBytes, err := io.ReadAll(io.LimitReader(temp, MaxAttachmentBytes+1))
			crud.CheckInt(err, "read docx failed")
			spec, err := docgen.InspectDocx(rawBytes)
			if err != nil {
				crud.Fail(apperr.NewValidation(err.Error()))
			}
			sb, _ := json.Marshal(spec)
			specJSON = string(sb)
			contentType = docgen.ContentTypeDocx
		} else {
			kind = domainatt.KindStatic
		}
		crud.CheckInt(temp.Close(), "temp close failed")
		finalPath := filepath.Join(storageDir, id)
		crud.CheckInt(os.Rename(tempPath, finalPath), "commit failed")
		created, err := h.store.CreateAttachment(r.Context(), store.Attachment{
			ID: id, Name: name, Kind: kind, SpecJSON: specJSON, ContentType: contentType, StorageName: id,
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

func (h *Handler) CreateDynamic(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		if h.store == nil {
			crud.Fail(apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		}
		req := crud.MustDecode[dto.CreateDynamicAttachmentRequest](r)
		kind := strings.TrimSpace(req.Kind)
		if kind != domainatt.KindPDFDoc && kind != domainatt.KindICSInvite {
			crud.Fail(apperr.NewValidationKey(msg.M("attachment.dynamic_kind_invalid", nil)))
		}
		name := sanitizeFilename(req.Name)
		if name == "" {
			crud.Fail(apperr.NewValidationKey(msg.M("attachment.invalid_name", nil)))
		}
		if kind == domainatt.KindPDFDoc && !strings.HasSuffix(strings.ToLower(name), ".pdf") {
			name += ".pdf"
		}
		if kind == domainatt.KindICSInvite && !strings.HasSuffix(strings.ToLower(name), ".ics") {
			name += ".ics"
		}
		specStr := strings.TrimSpace(string(req.Spec))
		id, err := secret.Token(128)
		crud.CheckInt(err, "id failed")
		item := store.Attachment{ID: id, Name: name, Kind: kind, SpecJSON: specStr}
		ca, err := docgen.Compile(item, nil)
		failDocgenValidation(err)
		sample, err := ca.Render(docgen.SampleVars("", "", "", "", "", string(i18n.Lang(r.Context()))))
		failDocgenValidation(err)
		sum := sha256.Sum256(sample.Data)
		item.ContentType = sample.ContentType
		item.SizeBytes = int64(len(sample.Data))
		item.SHA256 = hex.EncodeToString(sum[:])
		created, err := h.store.CreateAttachment(r.Context(), item)
		crud.CheckInt(err, "create dynamic attachment failed")
		crud.Audit(h.audit, r, "attachment_created", "attachment", created.ID, auditMetadata(created))
		response.WriteJSON(w, http.StatusCreated, created)
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		item, err := h.store.GetAttachment(r.Context(), id)
		item = crud.Lookup("attachment.not_found", "", item, err)
		req := crud.MustDecode[dto.UpdateAttachmentRequest](r)
		if req.Name != nil {
			name := sanitizeFilename(*req.Name)
			crud.ReqVal(name != "", "attachment.invalid_name")
			item.Name = name
		}
		curKind := item.EffectiveKind()
		nextKind := curKind
		if req.Kind != nil && strings.TrimSpace(*req.Kind) != "" {
			nextKind = strings.TrimSpace(*req.Kind)
		}
		switch nextKind {
		case domainatt.KindPDFDoc, domainatt.KindICSInvite:
			if curKind != nextKind {
				crud.Fail(apperr.NewValidationKey(msg.M("attachment.cannot_change_kind", nil)))
			}
			if req.Spec != nil {
				item.SpecJSON = strings.TrimSpace(string(*req.Spec))
			}
			ext := ".pdf"
			if nextKind == domainatt.KindICSInvite {
				ext = ".ics"
			}
			if !strings.HasSuffix(strings.ToLower(item.Name), ext) {
				item.Name += ext
			}
			ca, err := docgen.Compile(item, nil)
			failDocgenValidation(err)
			sample, err := ca.Render(docgen.SampleVars("", "", "", "", "", string(i18n.Lang(r.Context()))))
			failDocgenValidation(err)
			sum := sha256.Sum256(sample.Data)
			item.ContentType = sample.ContentType
			item.SizeBytes = int64(len(sample.Data))
			item.SHA256 = hex.EncodeToString(sum[:])

		case domainatt.KindDocxTemplate:
			if !item.NeedsDiskFile() || item.StorageName == "" {
				crud.Fail(apperr.NewValidationKey(msg.M("attachment.docx_requires_file", nil)))
			}
			if !strings.HasSuffix(strings.ToLower(item.Name), ".docx") {
				crud.Fail(apperr.NewValidationKey(msg.M("attachment.docx_only", nil)))
			}
			storedPath, err := attachmentfile.StoragePath(h.getStorageDir(), item.StorageName)
			crud.CheckInt(err, "invalid path")
			rawBytes, err := os.ReadFile(storedPath)
			crud.CheckInt(err, "read docx failed")
			spec, err := docgen.InspectDocx(rawBytes)
			failDocgenValidation(err)
			sb, _ := json.Marshal(spec)
			item.Kind = domainatt.KindDocxTemplate
			item.SpecJSON = string(sb)
			item.ContentType = docgen.ContentTypeDocx

		case domainatt.KindStatic:
			if !item.NeedsDiskFile() || item.StorageName == "" {
				crud.Fail(apperr.NewValidationKey(msg.M("attachment.virtual_cannot_static", nil)))
			}
			item.Kind = domainatt.KindStatic
			item.SpecJSON = ""

		default:
			crud.Fail(apperr.NewValidationKey(msg.M("attachment.dynamic_kind_invalid", nil)))
		}
		updated, err := h.store.UpdateAttachment(r.Context(), item)
		crud.CheckInt(err, "update attachment failed")
		crud.Audit(h.audit, r, "attachment_updated", "attachment", updated.ID, auditMetadata(updated))
		response.WriteJSON(w, http.StatusOK, updated)
	})
}

func failDocgenValidation(err error) {
	if err == nil {
		return
	}
	var ae *apperr.AppError
	if errors.As(err, &ae) {
		crud.Fail(ae)
	}
	crud.Fail(apperr.NewValidation(err.Error()))
}

func (h *Handler) renderDynamicSample(item store.Attachment, vars docgen.RenderVars) docgen.RenderResult {
	var fileBytes []byte
	if item.NeedsDiskFile() {
		storedPath, err := attachmentfile.StoragePath(h.getStorageDir(), item.StorageName)
		crud.CheckInt(err, "invalid path")
		fileBytes, err = os.ReadFile(storedPath)
		if errors.Is(err, os.ErrNotExist) {
			crud.Fail(apperr.NewNotFoundKey(msg.M("attachment.file_missing", nil)).WithCause(err))
		}
		crud.CheckInt(err, "read failed")
	}
	ca, err := docgen.Compile(item, fileBytes)
	failDocgenValidation(err)
	res, err := ca.Render(vars)
	crud.CheckInt(err, "render dynamic attachment failed")
	return res
}

func (h *Handler) Preview(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		item, err := h.store.GetAttachment(r.Context(), r.PathValue("id"))
		item = crud.Lookup("attachment.not_found", "", item, err)
		var req dto.PreviewAttachmentRequest
		if r.Body != nil && r.ContentLength != 0 {
			crud.Check(crud.Decode(r, &req))
		}
		if !item.IsDynamic() {
			h.serveDiskFile(w, r, item)
			return
		}
		res := h.renderDynamicSample(item, docgen.SampleVars(req.Email, req.DisplayName, req.OrgName, req.ClickURL, req.QRURL, string(i18n.Lang(r.Context()))))
		disp := "inline"
		if r.URL.Query().Get("download") == "1" {
			disp = response.AttachmentFilename(res.Filename)
		}
		for k, v := range map[string]string{
			"Content-Type": res.ContentType, "Content-Disposition": disp,
			"Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff",
		} {
			w.Header().Set(k, v)
		}
		http.ServeContent(w, r, res.Filename, cmp.Or(item.CreatedAt.Time, time.Now()), bytes.NewReader(res.Data))
	})
}

func (h *Handler) serveDiskFile(w http.ResponseWriter, r *http.Request, item store.Attachment) {
	storedPath, err := attachmentfile.StoragePath(h.getStorageDir(), item.StorageName)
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
		if !item.NeedsDiskFile() {
			res := h.renderDynamicSample(item, docgen.SampleVars("", "", "", "", "", string(i18n.Lang(r.Context()))))
			for k, v := range map[string]string{
				"Content-Type": res.ContentType, "Content-Disposition": response.AttachmentFilename(res.Filename),
				"Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff",
			} {
				w.Header().Set(k, v)
			}
			http.ServeContent(w, r, res.Filename, cmp.Or(item.CreatedAt.Time, time.Now()), bytes.NewReader(res.Data))
			return
		}
		h.serveDiskFile(w, r, item)
	})
}

func (h *Handler) deleteFileAndRow(ctx context.Context, id string) (store.Attachment, *apperr.AppError, error) {
	h.fileMu.Lock()
	defer h.fileMu.Unlock()
	item, err := h.store.GetAttachment(ctx, id)
	if err != nil {
		return item, lookupErr(err), err
	}
	if !item.NeedsDiskFile() || item.StorageName == "" {
		if err := h.store.DeleteAttachment(ctx, id); err != nil {
			return item, lookupErr(err), err
		}
		return item, nil, nil
	}
	originalPath, err := attachmentfile.StoragePath(h.getStorageDir(), item.StorageName)
	if err != nil {
		return item, apperr.NewInternal("invalid path", err), err
	}
	tombstone, renamed := originalPath+".deleting", false
	if err := os.Rename(originalPath, tombstone); err == nil {
		renamed = true
	} else if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(tombstone); statErr == nil {
			renamed = true
		}
	} else {
		return item, apperr.NewInternal("prepare delete failed", err), err
	}
	if err := h.store.DeleteAttachment(ctx, id); err != nil {
		if renamed {
			_ = os.Rename(tombstone, originalPath)
		}
		return item, lookupErr(err), err
	}
	if err := os.Remove(tombstone); err != nil && !errors.Is(err, os.ErrNotExist) {
		logutil.Warnf("remove attachment tombstone %s: %v", tombstone, err)
	}
	return item, nil, nil
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		refs, err := h.findAttachmentReferences(r.Context(), id)
		crud.CheckInt(err, "refs failed")
		if len(refs) > 0 {
			crud.Fail(apperr.NewConflictKey(msg.M("attachment.still_referenced", msg.Params{"refs": strings.Join(refs, "、")})))
		}
		item, aerr, _ := h.deleteFileAndRow(r.Context(), id)
		if aerr != nil {
			crud.Fail(aerr)
		}
		crud.Audit(h.audit, r, "attachment_deleted", "attachment", id, auditMetadata(item))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		refs, err := h.findAttachmentReferences(ctx, id)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			return apperr.NewConflictKey(msg.M("attachment.still_referenced", msg.Params{"refs": strings.Join(refs, "、")}))
		}
		_, _, err = h.deleteFileAndRow(ctx, id)
		return err
	}, h.audit, "attachments_batch_deleted", "attachment")
}

func (h *Handler) findAttachmentReferences(ctx context.Context, id string) ([]string, error) {
	seen, refs := map[string]bool{}, []string(nil)
	add := func(label string) {
		if label != "" && !seen[label] {
			seen[label] = true
			refs = append(refs, label)
		}
	}
	if fast, ok := h.store.(interface {
		ListEmailTemplateNamesByAttachment(context.Context, string) ([]string, error)
	}); ok {
		names, err := fast.ListEmailTemplateNamesByAttachment(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			add(i18n.RenderCtx(ctx, msg.M("attachment.ref_email_template", msg.Params{"name": name})))
		}
	} else {
		emailTemplates, _, err := h.store.ListEmailTemplates(ctx, "", "", "", 0, 0)
		if err != nil {
			return nil, err
		}
		for _, tmpl := range emailTemplates {
			if slices.Contains(tmpl.AttachmentIDs, id) {
				add(i18n.RenderCtx(ctx, msg.M("attachment.ref_email_template", msg.Params{"name": tmpl.Name})))
			}
		}
	}
	codeTemplates, _, err := h.store.ListCodeTemplates(ctx, 0, 0)
	if err != nil {
		return nil, err
	}
	for _, tmpl := range codeTemplates {
		if jsonContainsString(tmpl.PostProcess, id) {
			add(i18n.RenderCtx(ctx, msg.M("attachment.ref_code_template", msg.Params{"name": tmpl.Name})))
		}
	}
	profiles, _, err := h.store.ListProfiles(ctx, "", 0, 0)
	if err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		if jsonContainsString(profile.Config, id) {
			add(i18n.RenderCtx(ctx, msg.M("attachment.ref_postprocess_profile", msg.Params{"name": profile.Name})))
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
	if name == "." || name == ".." {
		return ""
	}
	if runes := []rune(name); len(runes) > 255 {
		return string(runes[:255])
	}
	return name
}

func auditMetadata(item store.Attachment) string {
	if data, err := json.Marshal(map[string]any{"name": item.Name, "kind": item.EffectiveKind(), "size_bytes": item.SizeBytes, "sha256": item.SHA256}); err == nil {
		return string(data)
	}
	return "{}"
}

package site

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/attachmentfile"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/validator"
)

func (h *Handler) Certificate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		ss := h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		isDomain := ss.ServingMode == string(domainsite.ServingModeDomain)
		isPortHTTPS := !isDomain && ss.Scheme == string(domainsite.SchemeHTTPS)
		crud.ReqVal(isDomain || isPortHTTPS, "site.cert_needs_domain")
		normHost := func(s string) string {
			if s = strings.TrimSpace(s); isPortHTTPS && s == "" {
				return "port"
			}
			return s
		}
		switch r.Method {
		case http.MethodGet:
		case http.MethodPost:
			req := crud.MustDecode[struct {
				Hostname    string `json:"hostname"`
				Certificate string `json:"certificate"`
				PrivateKey  string `json:"private_key"`
			}](r)
			host, v := normHost(req.Hostname), validator.NewCtx(r.Context())
			if isDomain {
				v.Required("hostname", host)
			}
			v.Required("certificate", req.Certificate)
			v.Required("private_key", req.PrivateKey)
			crud.MustValid(v)
			if err := h.siteRunner.SetCertificate(ss, host, req.Certificate, req.PrivateKey); err != nil {
				crud.Fail(apperr.NewValidation(err.Error()))
			}
			crud.Audit(h.audit, r, "site_cert_uploaded", "site_service", id, fmt.Sprintf(`{"hostname":%q}`, domainsite.NormalizeHostname(host)))
		case http.MethodDelete:
			host := normHost(r.URL.Query().Get("hostname"))
			crud.ReqVal(host != "", "site.hostname_missing")
			crud.CheckInt(h.siteRunner.ClearCertificate(ss, host), "cert remove failed")
			crud.Audit(h.audit, r, "site_cert_removed", "site_service", id, fmt.Sprintf(`{"hostname":%q}`, domainsite.NormalizeHostname(host)))
		default:
			response.WriteMethodNotAllowed(w, r)
			return
		}
		response.WriteJSON(w, http.StatusOK, h.siteRunner.CertificateStatus(ss))
	})
}

func (h *Handler) invalidateSiteAssets(siteID string) {
	if inv, ok := h.siteRunner.(interface{ InvalidateSiteAssets(string) }); ok {
		inv.InvalidateSiteAssets(siteID)
	}
}

func (h *Handler) Favicon(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		switch r.Method {
		case http.MethodGet:
		case http.MethodPut:
			name := crud.MustDecode[struct {
				AssetName string `json:"asset_name"`
			}](r).AssetName
			crud.ReqVal(strings.TrimSpace(name) != "", "error.validation")
			crud.MustLookupErr(h.store.SetSiteFavicon(r.Context(), id, name), "site.favicon_asset_missing", "site.favicon_set_failed")
			h.invalidateSiteAssets(id)
		case http.MethodDelete:
			crud.MustLookupErr(h.store.SetSiteFavicon(r.Context(), id, ""), "site.favicon_asset_missing", "site.favicon_clear_failed")
			h.invalidateSiteAssets(id)
		default:
			response.WriteMethodNotAllowed(w, r)
			return
		}
		ss := h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		response.WriteJSON(w, http.StatusOK, dto.SiteFaviconResponse{ID: ss.ID, FaviconAssetID: ss.FaviconAssetID})
	})
}

func (h *Handler) ListAssets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		assets := crud.Must(h.store.ListSiteAssets(r.Context(), r.PathValue("id")))
		if assets == nil {
			assets = []store.SiteAsset{}
		}
		response.WriteJSON(w, http.StatusOK, dto.SiteAssetsResponse{Assets: assets})
	})
}

func (h *Handler) UploadAsset(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		siteID := r.PathValue("id")
		h.mustGetSite(r, siteID, "site.not_found", "asset upload failed")
		crud.ReqVal(r.ParseMultipartForm(4<<20) == nil, "site.asset_too_large")
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		crud.ReqVal(err == nil, "site.file_missing")
		defer file.Close()
		name := sanitizeAssetName(header.Filename)
		crud.ReqVal(domainsite.ValidAssetName(name), "site.asset_invalid_name")
		crud.ReqInt(h.assetsDir != "", "asset upload failed")
		storageName := crud.Must(secret.Token(128))
		crud.CheckInt(os.MkdirAll(h.assetsDir, 0700), "asset upload failed")
		temp := crud.Must(os.CreateTemp(h.assetsDir, ".upload-*"))
		defer func() { _ = temp.Close(); _ = os.Remove(temp.Name()) }()
		crud.CheckInt(temp.Chmod(0600), "asset upload failed")
		hash := sha256.New()
		size := crud.Must(io.Copy(io.MultiWriter(temp, hash), io.LimitReader(file, domainsite.MaxAssetBytes+1)))
		crud.ReqVal(size <= domainsite.MaxAssetBytes, "site.asset_too_large")
		crud.Must(temp.Seek(0, io.SeekStart))
		sniff, contentType := make([]byte, 512), "application/octet-stream"
		if n, _ := io.ReadFull(temp, sniff); n > 0 {
			contentType = cmp.Or(http.DetectContentType(sniff[:n]), contentType)
		}
		contentType = refineAssetContentType(name, contentType)
		crud.CheckInt(temp.Close(), "asset upload failed")
		finalPath := crud.Must(attachmentfile.StoragePath(h.assetsDir, storageName))
		crud.CheckInt(os.Rename(temp.Name(), finalPath), "asset upload failed")
		asset, previous, err := h.store.UpsertSiteAsset(r.Context(), store.SiteAsset{
			SiteID: siteID, Name: name, ContentType: contentType, SizeBytes: size,
			SHA256: hex.EncodeToString(hash.Sum(nil)), StorageName: storageName,
		})
		if err != nil {
			_ = os.Remove(finalPath)
			crud.Fail(apperr.NewInternal("asset upload failed", err))
		}
		h.removeAssetFile(previous)
		h.invalidateSiteAssets(siteID)
		crud.Audit(h.audit, r, "site_asset_upload", "site_asset", asset.ID, fmt.Sprintf(`{"site":%q,"name":%q,"size":%d}`, siteID, asset.Name, asset.SizeBytes))
		response.WriteJSON(w, http.StatusCreated, asset)
	})
}

func (h *Handler) DeleteAsset(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		siteID, assetID := r.PathValue("id"), r.PathValue("aid")
		storageName, err := h.store.DeleteSiteAsset(r.Context(), siteID, assetID)
		crud.MustLookupErr(err, "site.asset_not_found", "asset delete failed")
		h.removeAssetFile(storageName)
		h.invalidateSiteAssets(siteID)
		crud.Audit(h.audit, r, "site_asset_delete", "site_asset", assetID, "")
		w.WriteHeader(http.StatusNoContent)
	})
}

func refineAssetContentType(name, detected string) string {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(detected)), ";")
	base = strings.TrimSpace(base)
	if base != "" && base != "text/plain" && base != "text/xml" && base != "application/xml" && base != "application/octet-stream" {
		return detected
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".pdf":
		return "application/pdf"
	default:
		return detected
	}
}

func sanitizeAssetName(filename string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(filepath.Base(strings.ReplaceAll(filename, `\`, "/"))) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := strings.TrimLeft(b.String(), ".-")
	if len(out) > 120 {
		out = out[len(out)-120:]
	}
	return strings.TrimSpace(out)
}

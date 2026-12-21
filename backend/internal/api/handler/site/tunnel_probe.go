package site

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/logutil"
	"fishtool/internal/service/cftunnel"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
	"fishtool/pkg/safeweb"
)

func (h *Handler) saveSiteCFTunnelToken(ctx context.Context, siteID, plainToken string) error {
	tok := strings.TrimSpace(plainToken)
	if tok == "" {
		return h.store.SetSiteCFTunnelToken(ctx, siteID, "")
	}
	if h.secretSvc == nil {
		return errors.New("secret service unavailable")
	}
	enc, err := h.secretSvc.Encrypt(tok, shared.LabelSiteCFTunnelToken)
	if err != nil {
		return err
	}
	return h.store.SetSiteCFTunnelToken(ctx, siteID, enc)
}

func (h *Handler) loadSiteCFTunnelToken(ctx context.Context, siteID string) (string, error) {
	enc, err := h.store.GetSiteCFTunnelToken(ctx, siteID)
	if err != nil || enc == "" {
		return "", err
	}
	if h.secretSvc == nil {
		return "", errors.New("secret service unavailable")
	}
	return h.secretSvc.Decrypt(enc, shared.LabelSiteCFTunnelToken)
}

func (h *Handler) cancelAutoStartTunnel(siteID string) {
	if h == nil || siteID == "" {
		return
	}
	h.tunnelAutoMu.Lock()
	entry := h.tunnelAutoCancels[siteID]
	delete(h.tunnelAutoCancels, siteID)
	h.tunnelAutoMu.Unlock()
	if entry != nil && entry.cancel != nil {
		entry.cancel()
	}
}

func (h *Handler) maybeAutoStartTunnel(ss store.SiteService) {
	in := ss.Config.Ingress
	if h.tunnel == nil || h.tunnel.IsActive(ss.ID) || !in.TunnelAutoStart {
		return
	}
	opts := cftunnel.StartOptions{Protocol: in.TunnelProtocol}
	switch in.TunnelMode {
	case domainsite.IngressModeQuickTunnel:
		opts.Mode, opts.SyncPublicURL = cftunnel.ModeQuick, in.TunnelSyncPublicURL
	case domainsite.IngressModeNamedTunnel:
		tok, err := h.loadSiteCFTunnelToken(context.Background(), ss.ID)
		if err != nil {
			logutil.Warnf("site %s: decrypt saved cf tunnel token failed: %v", ss.ID, err)
		}
		if err != nil || strings.TrimSpace(tok) == "" {
			return
		}
		opts.Mode, opts.TunnelToken = cftunnel.ModeNamed, tok
	default:
		return
	}
	if !h.tunnel.Status(ss.ID).BinaryAvailable {
		logutil.Infof("site %s: skipping cloudflare tunnel auto-start (cloudflared binary not installed)", ss.ID)
		return
	}
	autoCtx, cancel := context.WithCancel(context.Background())
	entry := &tunnelAutoEntry{cancel: cancel}
	h.tunnelAutoMu.Lock()
	if h.tunnelAutoCancels == nil {
		h.tunnelAutoCancels = make(map[string]*tunnelAutoEntry)
	}
	if prev := h.tunnelAutoCancels[ss.ID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	h.tunnelAutoCancels[ss.ID] = entry
	h.tunnelAutoMu.Unlock()
	go func() {
		defer func() {
			cancel()
			h.tunnelAutoMu.Lock()
			if h.tunnelAutoCancels[ss.ID] == entry {
				delete(h.tunnelAutoCancels, ss.ID)
			}
			h.tunnelAutoMu.Unlock()
		}()
		if autoCtx.Err() != nil || (h.siteRunner != nil && !h.siteRunner.IsRunning(ss.ID)) {
			return
		}
		if _, err := h.tunnel.Start(autoCtx, ss, opts); err != nil &&
			!errors.Is(err, cftunnel.ErrTunnelAlreadyRunning) && !errors.Is(err, context.Canceled) {
			logutil.Warnf("site %s: auto-start cloudflare tunnel failed: %v", ss.ID, err)
		}
		h.publishStatus(ss.ID)
	}()
}

func (h *Handler) TunnelStatus(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		st := cftunnel.SiteTunnelStatus{SiteID: id, State: cftunnel.StateStopped}
		if h.tunnel != nil {
			st = h.tunnel.Status(id)
		}
		response.WriteJSON(w, http.StatusOK, st)
	})
}

func (h *Handler) TunnelStart(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		crud.ReqInt(h.tunnel != nil, "tunnel manager unavailable")
		ss := h.mustGetSite(r, id, "site.not_found", "site.service_query_failed")
		if h.siteRunner == nil || !h.siteRunner.IsRunning(id) {
			crud.Fail(apperr.NewPrecondition("site must be running before starting a Cloudflare Quick Tunnel"))
		}
		var opts cftunnel.StartOptions
		if r.Body != nil && r.ContentLength != 0 {
			opts = crud.MustDecode[cftunnel.StartOptions](r)
		}
		reqMode := cmp.Or(strings.ToLower(strings.TrimSpace(opts.Mode)), cftunnel.ModeQuick)
		if opts.Mode == "" && (strings.TrimSpace(opts.TunnelToken) != "" || ss.Config.Ingress.TunnelMode == domainsite.IngressModeNamedTunnel) {
			reqMode = cftunnel.ModeNamed
		}
		opts.Mode, opts.Protocol = reqMode, cmp.Or(strings.TrimSpace(opts.Protocol), ss.Config.Ingress.TunnelProtocol)
		if reqMode != cftunnel.ModeNamed {
			opts.TunnelToken = ""
		} else if strings.TrimSpace(opts.TunnelToken) == "" {
			opts.TunnelToken = crud.Must(h.loadSiteCFTunnelToken(r.Context(), id))
			crud.ReqVal(strings.TrimSpace(opts.TunnelToken) != "", "site.tunnel_token_required")
		}
		st, err := h.tunnel.Start(r.Context(), ss, opts)
		if err != nil {
			switch {
			case errors.Is(err, cftunnel.ErrBinaryNotFound):
				crud.Fail(apperr.NewPreconditionKey(msg.M("site.tunnel_binary_missing", nil)))
			case errors.Is(err, cftunnel.ErrTunnelAlreadyRunning):
				crud.Fail(apperr.NewConflictKey(msg.M("site.tunnel_already_running", nil)))
			default:
				crud.Fail(apperr.NewServiceUnavailableKey(msg.M("site.tunnel_start_failed", map[string]any{"detail": err.Error()})).WithCause(err))
			}
		}
		crud.Audit(h.audit, r, "site_tunnel_started", "site_service", id, fmt.Sprintf(`{"public_url":%q,"sync_public_url":%t,"protocol":%q,"named_tunnel":%t}`, st.PublicURL, st.SyncedPublicURL, st.Protocol, strings.TrimSpace(opts.TunnelToken) != ""))
		h.publishStatus(id)
		response.WriteJSON(w, http.StatusOK, st)
	})
}

func (h *Handler) TunnelStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if h.tunnel == nil {
		response.WriteJSON(w, http.StatusOK, cftunnel.SiteTunnelStatus{SiteID: id, State: cftunnel.StateStopped})
		return
	}
	st := h.tunnel.Stop(id)
	h.auditLog(r, "site_tunnel_stopped", "site_service", id)
	h.publishStatus(id)
	response.WriteJSON(w, http.StatusOK, st)
}

func (h *Handler) TunnelPreviewLink(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, origin := r.PathValue("id"), ""
		if h.tunnel != nil {
			origin = strings.TrimRight(h.tunnel.ActiveURL(id), "/")
		}
		if origin == "" {
			crud.Fail(apperr.NewPreconditionKey(msg.M("site.tunnel_not_active", nil)))
		}
		h.issuePreviewLink(w, r, id, origin, "site_tunnel_preview_link_created")
	})
}

func (h *Handler) TunnelInstallBinary(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		crud.ReqInt(h.tunnel != nil, "tunnel manager unavailable")
		if err := h.tunnel.StartBinaryDownload(); err != nil {
			switch {
			case errors.Is(err, cftunnel.ErrDownloadInProgress):
				crud.Fail(apperr.NewConflictKey(msg.M("site.tunnel_download_in_progress", nil)))
			case errors.Is(err, cftunnel.ErrDownloadUnsupported):
				crud.Fail(apperr.NewValidationKey(msg.M("site.tunnel_download_unsupported", nil)))
			default:
				crud.Fail(apperr.NewInternal("cloudflared download failed", err))
			}
		}
		h.auditLog(r, "site_tunnel_binary_download", "system_setting", "cloudflared")
		response.WriteJSON(w, http.StatusAccepted, h.tunnel.Status(""))
	})
}

func (h *Handler) allowPrivateTargets(ctx context.Context) bool {
	if h.store == nil {
		return true
	}
	if raw, ok, err := h.store.GetSystemSetting(ctx, "connectivity"); err == nil && ok {
		var stored struct {
			AllowPrivateTargets *bool `json:"allow_private_targets"`
		}
		if json.Unmarshal([]byte(raw), &stored) == nil && stored.AllowPrivateTargets != nil {
			return *stored.AllowPrivateTargets
		}
	}
	return true
}

func effectiveSiteProbeBase(ss store.SiteService) string {
	if base := strings.TrimRight(strings.TrimSpace(ss.PublicURL), "/"); base != "" {
		return base
	}
	if ss.ServingMode == string(domainsite.ServingModeDomain) && len(ss.Hostnames) > 0 {
		return cmp.Or(strings.TrimSpace(ss.Scheme), string(domainsite.SchemeHTTPS)) + "://" + strings.TrimSpace(ss.Hostnames[0])
	}
	if bind := strings.TrimSpace(ss.BindAddr); bind != "" && bind != "0.0.0.0" && bind != "::" && ss.Port > 0 {
		return cmp.Or(strings.TrimSpace(ss.Scheme), string(domainsite.SchemeHTTP)) + "://" + net.JoinHostPort(bind, strconv.Itoa(ss.Port))
	}
	return ""
}

func (h *Handler) ProbeURL(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		ss := h.mustGetSite(r, r.PathValue("id"), "site.not_found", "site.service_query_failed")
		running, base := h.siteRunner != nil && h.siteRunner.IsRunning(ss.ID), effectiveSiteProbeBase(ss)
		resp := dto.SiteProbeURLResponse{SiteID: ss.ID, SiteRunning: running, PublicURL: strings.TrimSpace(ss.PublicURL), ResolvedIPs: []string{}}
		start := time.Now()
		reply := func(timed bool, errMsg, caveat string) {
			if timed {
				resp.LatencyMS = time.Since(start).Milliseconds()
			}
			resp.Error, resp.Caveat = errMsg, caveat
			response.WriteJSON(w, http.StatusOK, resp)
		}
		if base == "" {
			reply(false, "site has no configured public_url or concrete bind address to probe", "Set public_url (e.g. https://drill.example.com or http://<reachable-ip>:<port>) before probing.")
			return
		}
		u, perr := url.Parse(base)
		if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			reply(false, "public_url is not a valid http/https URL", "Fix public_url to include scheme and host.")
			return
		}
		openPrefix := ss.Config.EffectivePrefixes().Open
		resp.ProbedURL = strings.TrimRight(base, "/") + "/" + openPrefix + "/probe"
		probeCtx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		start = time.Now()
		hostname := u.Hostname()
		var resolved []netip.Addr
		if literal, err := netip.ParseAddr(hostname); err == nil {
			resolved = []netip.Addr{literal}
		} else if addrs, lerr := net.DefaultResolver.LookupNetIP(probeCtx, "ip", hostname); lerr != nil || len(addrs) == 0 {
			errMsg := "DNS lookup returned no IP addresses"
			if lerr != nil {
				errMsg = fmt.Sprintf("DNS lookup failed: %v", lerr)
			}
			reply(true, errMsg, "Verify DNS records for public_url before launching the drill.")
			return
		} else {
			resolved = addrs
		}
		allowPrivate := h.allowPrivateTargets(r.Context())
		for i, a := range resolved {
			a = a.Unmap()
			resolved[i] = a
			resp.ResolvedIPs = append(resp.ResolvedIPs, a.String())
			if !safeweb.IsAllowedAddr(a, allowPrivate) {
				reply(true, fmt.Sprintf("refused to probe restricted IP %s (metadata/link-local/private range)", a.String()), "public_url points to a restricted IP range under current connectivity policy.")
				return
			}
		}
		cli := safeweb.NewOutboundClient(safeweb.OutboundPolicy{
			AllowPrivate:      allowPrivate,
			DisableRedirects:  true,
			DisableKeepAlives: true,
			Timeout:           4 * time.Second,
			DialTimeout:       4 * time.Second,
			TLSServerName:     hostname,
		})
		if tr, ok := cli.Transport.(*http.Transport); ok {
			defer tr.CloseIdleConnections()
		}
		req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, resp.ProbedURL, nil)
		if err != nil {
			reply(true, err.Error(), "Could not build probe request.")
			return
		}
		req.Header.Set("User-Agent", "phishguard-self-probe/1.0")
		httpResp, err := cli.Do(req)
		resp.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			caveat := "Server-side self-probe failed. Common causes: cloud security group or host firewall blocking the port, reverse proxy misconfiguration, or cloud VPC lacking EIP hairpin NAT (self-dialing own public IP). Verify from an external client using sites_preview_link."
			if !running {
				caveat = "Site service is currently stopped; start it with sites_start before probing."
			}
			reply(false, err.Error(), caveat)
			return
		}
		defer httpResp.Body.Close()
		resp.Reachable, resp.HTTPStatus = true, httpResp.StatusCode
		if httpResp.TLS != nil {
			resp.TLSVersion = map[uint16]string{tls.VersionTLS13: "TLS 1.3", tls.VersionTLS12: "TLS 1.2", tls.VersionTLS11: "TLS 1.1", tls.VersionTLS10: "TLS 1.0"}[httpResp.TLS.Version]
		}
		resp.MatchedPhishGuard = httpResp.StatusCode == http.StatusOK && strings.HasPrefix(strings.ToLower(httpResp.Header.Get("Content-Type")), "image/gif") && strings.Contains(strings.ToLower(httpResp.Header.Get("Cache-Control")), "no-store")
		resp.Caveat = fmt.Sprintf("Endpoint answered HTTP %d, but headers did not match PHISHGUARD's /%s/ probe fingerprint — another service or proxy may be answering on %s.", httpResp.StatusCode, openPrefix, base)
		if resp.MatchedPhishGuard {
			resp.Caveat = "Server-side self-probe reached PHISHGUARD's listener. If this server sits behind a cloud VPC/NAT or firewall, still confirm external recipient reachability from an outside network (e.g. opening sites_preview_link from the operator machine)."
		}
		response.WriteJSON(w, http.StatusOK, resp)
	})
}

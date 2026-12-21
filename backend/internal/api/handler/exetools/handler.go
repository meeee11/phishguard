package exetools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/logutil"
	beaconservice "fishtool/internal/service/beacon"
	"fishtool/internal/service/exebuild"
	exetoolsservice "fishtool/internal/service/exetools"
	llmsvc "fishtool/internal/service/llm"
	"fishtool/internal/service/postprocess"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/safeweb"
)

type Options struct {
	BeaconStore, TemplateStore, LLMStore, AttachmentStore, ProfileStore, BuildAuditStore store.Store
	EXEGenerator                                                                         *beaconservice.EXEGenerator
	Secret                                                                               *shared.SecretService
	Audit                                                                                shared.AuditFn
	AttachmentDir                                                                        string
}
type Handler struct {
	Options
	service  *exetoolsservice.Service
	buildSvc *exebuild.Service
}

func NewWithOptions(svc *exetoolsservice.Service, opts Options) *Handler {
	return &Handler{Options: opts, service: svc}
}
func (h *Handler) SetBuildService(svc *exebuild.Service) { h.buildSvc = svc }
func (h *Handler) SetAttachmentStore(s store.Store, dir string) {
	h.AttachmentStore, h.AttachmentDir = s, dir
}

const exeMIME = "application/x-msdownload"

func (h *Handler) HandleGenerateEXE(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		crud.ReqInt(h.buildSvc != nil, "exe build service not configured")
		r.Body = http.MaxBytesReader(w, r.Body, 50<<20)
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Minute))
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			crud.Fail(apperr.NewValidationKey(msg.M("exetools.invalid_multipart", nil)).WithCause(err))
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		shared.RunCommandedFingerprint(w, r, "exetools.generate_exe", func() string { return shared.MultipartFingerprint(r) }, func(w http.ResponseWriter, r *http.Request) {
			crud.Serve(w, r, func() {
				tplID, listenerID := r.FormValue("code_template_id"), r.FormValue("listener_id")
				crud.ReqVal(tplID != "" || listenerID != "", "exetools.target_required")
				req := exebuild.BuildRequest{
					CodeTemplateID: tplID, ListenerID: listenerID, TargetLabel: r.FormValue("target_label"),
					OverrideServerIP: r.FormValue("server_ip"), OverrideOutputName: r.FormValue("output_name"),
				}
				if v := r.FormValue("server_port"); v != "" {
					p, err := strconv.Atoi(v)
					crud.ReqVal(err == nil && p >= 1 && p <= 65535, "exetools.server_port_range")
					req.OverrideServerPort = &p
				}
				if v, ok := formValuePresent(r, "post_process_profile_id"); ok {
					req.ProfileID, req.ProfileIDSet = strings.TrimSpace(v), true
				}
				if raw, ok := formValuePresent(r, "post_process"); ok {
					steps, err := exebuild.ParseStepConfigs(raw)
					if err != nil {
						crud.Fail(apperr.NewValidationKey(msg.M(contract.ExeToolsInvalidPostProcess, msg.Params{"reason": err.Error()})))
					}
					req.InlineSteps, req.InlineStepsSet = steps, true
				}
				artifact, err := h.buildSvc.BuildFromTemplate(r.Context(), req)
				if err != nil {
					var inputErr *exebuild.InputError
					if errors.As(err, &inputErr) {
						s := inputErr.Error()
						if runes := []rune(s); len(runes) > 1200 {
							s = string(runes[:1200]) + "…"
						}
						crud.Fail(apperr.NewValidation(s).WithCause(err))
					}
					crud.Fail(apperr.NewInternal("generate exe", err))
				}
				crud.Audit(h.Audit, r, "exe_generated", "exe_build", "", fmt.Sprintf(`{"template":%q,"listener":%q,"output":%q}`, tplID, listenerID, artifact.Filename))
				writeDownload(w, artifact.Filename, exebuild.KindForFilename(artifact.Filename).ContentType(), artifact.Data)
			})
		})
	})
}
func (h *Handler) HandleMinGWCheck(w http.ResponseWriter, _ *http.Request) {
	if h.EXEGenerator == nil {
		response.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "generator not configured"})
		return
	}
	errMsg, err := "", h.EXEGenerator.CheckMinGW()
	if err != nil {
		errMsg = err.Error()
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"ok": err == nil, "error": errMsg, "compiler": h.EXEGenerator.CompilerPath()})
}

type peField struct {
	name string
	msg  msg.Message
}

func (h *Handler) withPE(w http.ResponseWriter, r *http.Request, fn func()) {
	crud.Serve(w, r, func() {
		if h.service == nil {
			crud.Fail(apperr.NewServiceUnavailableKey(msg.M("exetools.pe_unavailable", nil)))
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		fn()
	})
}
func (h *Handler) runPE(w http.ResponseWriter, r *http.Request, fields []peField, action, filename, mime string, fn func([]string) ([]byte, error)) {
	h.withPE(w, r, func() {
		paths := make([]string, len(fields))
		for i, f := range fields {
			paths[i] = mustSaveFormTemp(r, f.name, f.msg)
			defer os.Remove(paths[i])
		}
		data := crud.Must(fn(paths))
		crud.Audit(h.Audit, r, action, "exetools", "", "")
		writeDownload(w, filename, mime, data)
	})
}
func fieldMissing(field string) peField {
	return peField{field, msg.M(contract.ExeToolsMissingField, msg.Params{"field": field})}
}
func fileField() peField { return peField{"file", msg.M("exetools.missing_file", nil)} }
func (h *Handler) HandleExtractSignature(w http.ResponseWriter, r *http.Request) {
	h.runPE(w, r, []peField{fileField()}, "pe_extract_signature", "signature.sig", "application/octet-stream", func(p []string) ([]byte, error) { return h.service.ExtractSignature(p[0]) })
}
func (h *Handler) HandleRemoveSignature(w http.ResponseWriter, r *http.Request) {
	h.runPE(w, r, []peField{fileField()}, "pe_remove_signature", "unsigned.exe", exeMIME, func(p []string) ([]byte, error) { return h.service.RemoveSignature(p[0]) })
}
func (h *Handler) HandleStripManifest(w http.ResponseWriter, r *http.Request) {
	h.runPE(w, r, []peField{fileField()}, "pe_strip_manifest", "stripped.exe", exeMIME, func(p []string) ([]byte, error) { return h.service.StripManifest(p[0]) })
}
func (h *Handler) HandleCopySignature(w http.ResponseWriter, r *http.Request) {
	h.runPE(w, r, []peField{fieldMissing("source"), fieldMissing("target")}, "pe_copy_signature", "signed.exe", exeMIME, func(p []string) ([]byte, error) { return h.service.CopySignature(p[0], p[1]) })
}
func (h *Handler) HandleReplaceIcon(w http.ResponseWriter, r *http.Request) {
	h.runPE(w, r, []peField{fieldMissing("file"), fieldMissing("icon")}, "pe_replace_icon", "iconed.exe", exeMIME, func(p []string) ([]byte, error) { return h.service.ReplaceIcon(p[0], p[1]) })
}
func (h *Handler) HandleCopyResources(w http.ResponseWriter, r *http.Request) {
	h.runPE(w, r, []peField{fieldMissing("file"), fieldMissing("source")}, "pe_copy_resources", "resources.exe", exeMIME, func(p []string) ([]byte, error) { return h.service.CopyAllResources(p[0], p[1]) })
}
func (h *Handler) HandleCheckSignature(w http.ResponseWriter, r *http.Request) {
	h.withPE(w, r, func() {
		tmp := mustSaveFormTemp(r, "file", msg.M("exetools.missing_file", nil))
		defer os.Remove(tmp)
		info := crud.Must(h.service.CheckSignature(tmp))
		crud.Audit(h.Audit, r, "pe_check_signature", "exetools", "", "")
		response.WriteJSON(w, http.StatusOK, info)
	})
}
func (h *Handler) HandleAddSignature(w http.ResponseWriter, r *http.Request) {
	h.withPE(w, r, func() {
		tmp := mustSaveFormTemp(r, "file", msg.M("exetools.missing_file", nil))
		defer os.Remove(tmp)
		sigFile, _, err := r.FormFile("sig")
		if err != nil {
			crud.Fail(apperr.NewValidationKey(msg.M("exetools.missing_sig", nil)).WithCause(err))
		}
		defer sigFile.Close()
		data := crud.Must(h.service.AddSignature(tmp, crud.Must(io.ReadAll(sigFile))))
		crud.Audit(h.Audit, r, "pe_add_signature", "exetools", "", "")
		writeDownload(w, "signed.exe", exeMIME, data)
	})
}
func (h *Handler) HandleFullProcess(w http.ResponseWriter, r *http.Request) {
	h.withPE(w, r, func() {
		fp := mustSaveFormTemp(r, "file", msg.M("exetools.missing_file", nil))
		defer os.Remove(fp)
		ip := mustSaveFormTemp(r, "icon", msg.M("exetools.missing_icon", nil))
		defer os.Remove(ip)
		var sp string
		if src, _, err := r.FormFile("source"); err == nil {
			defer src.Close()
			sp = crud.Must(saveTemp(src))
			defer os.Remove(sp)
		}
		data, err := h.service.FullProcess(fp, ip, sp)
		meta := ""
		if err != nil {
			if data == nil {
				crud.Fail(apperr.NewInternal("full process", err))
			}
			warning := strings.ReplaceAll(err.Error(), "\n", "; ")
			w.Header().Set("X-Process-Warning", warning)
			meta = fmt.Sprintf(`{"warning":%q}`, warning)
		}
		crud.Audit(h.Audit, r, "pe_full_process", "exetools", "", meta)
		writeDownload(w, "processed.exe", exeMIME, data)
	})
}
func mustSaveFormTemp(r *http.Request, field string, missing msg.Message) string {
	f, _, err := r.FormFile(field)
	if err != nil {
		crud.Fail(apperr.NewValidationKey(missing).WithCause(err))
	}
	defer f.Close()
	return crud.Must(saveTemp(f))
}
func saveTemp(r io.Reader) (string, error) {
	f, err := os.CreateTemp("", "fishtool-exe-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
func writeDownload(w http.ResponseWriter, name, mime string, data []byte) {
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", response.AttachmentFilename(name))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		logutil.Errorf("write download %s: %v", name, err)
	}
}
func formValuePresent(r *http.Request, key string) (string, bool) {
	pick := func(m map[string][]string) (string, bool) {
		vals, ok := m[key]
		if !ok || len(vals) == 0 {
			return "", ok
		}
		return vals[0], true
	}
	if r.MultipartForm != nil {
		if v, ok := pick(r.MultipartForm.Value); ok {
			return v, true
		}
	}
	return pick(r.PostForm)
}
func (h *Handler) readBoolSetting(ctx context.Context, key, field string) bool {
	if h.LLMStore != nil {
		if raw, ok, err := h.LLMStore.GetSystemSetting(ctx, key); err == nil && ok {
			var m map[string]*bool
			if json.Unmarshal([]byte(raw), &m) == nil && m[field] != nil {
				return *m[field]
			}
		}
	}
	return true
}
func (h *Handler) HandleCheckConnectivity(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		}](r)
		req.Host = strings.TrimSpace(req.Host)
		crud.ReqVal(req.Host != "" && req.Port > 0 && req.Port <= 65535, "exetools.host_port_required")
		allowPrivate := h.readBoolSetting(r.Context(), "connectivity", "allow_private_targets")
		addrs, err := safeweb.ResolveHost(r.Context(), req.Host, allowPrivate)
		crud.ReqVal(!errors.Is(err, safeweb.ErrBlockedURL), "exetools.target_out_of_range")
		crud.ReqVal(err == nil && len(addrs) > 0, "exetools.target_unresolvable")
		portStr := strconv.Itoa(req.Port)
		display := net.JoinHostPort(strings.Trim(req.Host, "[]"), portStr)
		crud.Audit(h.Audit, r, "exe_connectivity_test", "exetools", "", fmt.Sprintf(`{"addr":%q}`, display))
		dialCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		dialer := &net.Dialer{Timeout: 3 * time.Second}
		for _, ip := range addrs {
			if conn, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), portStr)); err == nil {
				_ = conn.Close()
				response.WriteJSON(w, http.StatusOK, map[string]any{
					"reachable": true,
					"message":   i18n.RenderCtx(r.Context(), msg.M("exetools.connectivity_ok", map[string]any{"addr": display})),
				})
				return
			}
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{"reachable": false, "message": i18n.T(r.Context(), "exetools.connectivity_failed")})
	})
}
func (h *Handler) HandleDefaultTemplate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		crud.ReqInt(postprocess.FireAndForgetTemplate != nil, "template not loaded")
		response.WriteJSON(w, http.StatusOK, map[string]string{"code": postprocess.FireAndForgetTemplate().Source})
	})
}
func (h *Handler) HandlePostProcessSteps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		response.WriteMethodNotAllowed(w, r)
		return
	}
	var steps any = []any{}
	if h.buildSvc != nil {
		steps = h.buildSvc.ListDefinitions()
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"steps": steps})
}
func mustNormalizeProfileCfg(raw string) string {
	steps, err := exebuild.ParseStepConfigs(raw)
	if err != nil {
		crud.Fail(apperr.NewValidationKey(msg.M(contract.ExeToolsProfileInvalidConfig, msg.Params{"reason": err.Error()})))
	}
	if len(steps) == 0 {
		return "[]"
	}
	return string(crud.Must(json.Marshal(steps)))
}
func (h *Handler) HandlePostProcessProfiles(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		crud.ReqInt(h.ProfileStore != nil, "profile store not configured")
		switch r.Method {
		case http.MethodGet:
			page, pageSize := shared.PageParams(r)
			items, total, err := h.ProfileStore.ListProfiles(r.Context(), r.URL.Query().Get("template"), page, pageSize)
			crud.WriteListResponse(w, r, items, total, page, pageSize, err, "list profiles")
		case http.MethodPost:
			p := crud.MustDecode[store.PostProcessProfile](r)
			crud.ReqVal(strings.TrimSpace(p.Name) != "", "exetools.profile_name_required")
			p.Config, p.Template = mustNormalizeProfileCfg(p.Config), cmp.Or(strings.TrimSpace(p.Template), exebuild.TemplateFireAndForget)
			created := crud.Must(h.ProfileStore.CreateProfile(r.Context(), p))
			crud.Audit(h.Audit, r, "create", "post_process_profile", created.ID, auditMeta(created.Name))
			response.WriteJSON(w, http.StatusCreated, created)
		default:
			response.WriteMethodNotAllowed(w, r)
		}
	})
}
func (h *Handler) HandlePostProcessProfileByID(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		crud.ReqInt(h.ProfileStore != nil, "profile store not configured")
		id := r.PathValue("id")
		get := func() store.PostProcessProfile {
			v, err := h.ProfileStore.GetProfile(r.Context(), id)
			return crud.Lookup("exetools.profile_not_found", "exetools.profile_query_failed", v, err)
		}
		switch r.Method {
		case http.MethodGet:
			response.WriteJSON(w, http.StatusOK, get())
		case http.MethodPut:
			existing, p := get(), crud.MustDecode[store.PostProcessProfile](r)
			existing.Name, existing.Template = cmp.Or(p.Name, existing.Name), cmp.Or(p.Template, existing.Template)
			if p.Config != "" {
				existing.Config = mustNormalizeProfileCfg(p.Config)
			}
			updated := crud.Must(h.ProfileStore.UpdateProfile(r.Context(), existing))
			crud.Audit(h.Audit, r, "update", "post_process_profile", id, auditMeta(updated.Name))
			response.WriteJSON(w, http.StatusOK, updated)
		case http.MethodDelete:
			crud.CheckInt(h.ProfileStore.DeleteProfile(r.Context(), id), "delete profile")
			crud.Audit(h.Audit, r, "delete", "post_process_profile", id, "")
			response.WriteJSON(w, http.StatusNoContent, nil)
		default:
			response.WriteMethodNotAllowed(w, r)
		}
	})
}
func (h *Handler) ListCodeTemplates(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	templates, total, err := h.TemplateStore.ListCodeTemplates(store.WithSearchFilter(r.Context(), r.URL.Query().Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, dto.CodeTemplateSummariesFromStore(templates), total, page, pageSize, err, "list code templates")
}
func (h *Handler) CreateCodeTemplate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		t := crud.Must(h.TemplateStore.CreateCodeTemplate(r.Context(), crud.MustDecodeValid[dto.CreateCodeTemplateRequest](r).CodeTemplate()))
		crud.Audit(h.Audit, r, "create", "code_template", t.ID, auditMeta(t.Name))
		response.WriteJSON(w, http.StatusCreated, dto.CodeTemplateResponseFromStore(t))
	})
}
func (h *Handler) GetCodeTemplate(w http.ResponseWriter, r *http.Request) {
	if t, ok := crud.GetByID(w, r, r.PathValue("id"), h.TemplateStore.GetCodeTemplate, "exetools.template_not_found", "exetools.template_query_failed"); ok {
		response.WriteJSON(w, http.StatusOK, dto.CodeTemplateResponseFromStore(t))
	}
}
func (h *Handler) UpdateCodeTemplate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.UpdateCodeTemplateRequest](r)
		v, err := h.TemplateStore.GetCodeTemplate(r.Context(), r.PathValue("id"))
		t := crud.Lookup("exetools.template_not_found", "exetools.template_query_failed", v, err)
		req.ApplyTo(&t)
		t = crud.Must(h.TemplateStore.UpdateCodeTemplate(r.Context(), t))
		crud.Audit(h.Audit, r, "update", "code_template", t.ID, auditMeta(t.Name))
		response.WriteJSON(w, http.StatusOK, dto.CodeTemplateResponseFromStore(t))
	})
}
func (h *Handler) DeleteCodeTemplate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		crud.CheckInt(h.TemplateStore.DeleteCodeTemplate(r.Context(), id), "delete code template")
		crud.Audit(h.Audit, r, "delete", "code_template", id, "")
		response.WriteJSON(w, http.StatusNoContent, nil)
	})
}
func (h *Handler) HandleBuildAudits(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		crud.ReqInt(h.BuildAuditStore != nil, "build audit store not configured")
		page, pageSize := shared.PageParams(r)
		q := r.URL.Query()
		res := q.Get("result")
		crud.ReqVal(res == "" || res == "success" || res == "failure", "exetools.invalid_result_filter")
		items, total, err := h.BuildAuditStore.ListBuildAudits(r.Context(), q.Get("code_template_id"), res, strings.TrimSpace(q.Get("q")), page, pageSize)
		crud.WriteListResponse(w, r, items, total, page, pageSize, err, "history failed")
	})
}
func auditMeta(name string) string {
	b, _ := json.Marshal(map[string]string{"name": name})
	return string(b)
}

const codeGenSystemPrompt = `Create compilable Windows C++ training telemetry templates for Fishtool (authorized security-awareness training only; NO persistence, privilege escalation, credential access, lateral movement, stealth, AV bypass, or external scanning).
Compile: MinGW-w64 x86_64-w64-mingw32-g++ -static -lws2_32 -liphlpapi -lgdiplus -lbcrypt -lole32 -lwinhttp -mwindows -O2 -s (WinHTTP, GDI+, BCrypt, /subsystem:windows).
Placeholders: {{SERVER_IP}} (string), {{SERVER_PORT}} (int, single HTTPS channel), {{PAYLOAD_ID}}, {{TARGET_LABEL}}, {{OBFUSCATE_KEY}}, {{OBFUSCATE_SALT}}; {{BEACON_PUBKEY_N_A}}/{{BEACON_PUBKEY_N_B}}/{{BEACON_PUBKEY_E}} are auto-injected via "beacon_crypto.h".
Include each marker ONCE: {{STEP_GLOBALS}} {{STEP_FUNCTIONS}} {{STEP_INIT}} {{STEP_COLLECT}} {{STEP_JSON_FIELDS}} {{STEP_AFTER_REPORT}} {{STEP_CLEANUP}}; declare bool g_abort = false; after {{STEP_INIT}} check if (g_abort) return 0;
Flow: in-memory GDI+ JPEG screenshot (IStream only, no temp files, no IP echo services) -> fire-and-forget HTTPS POST file frame then JSON frame to https://{{SERVER_IP}}:{{SERVER_PORT}}/ using beacon:: (send_json, send_file, capture_screenshot, encrypt_payload, random_hex; never send plaintext or reimplement RSA/GCM).
JSON fields: {"主机名":"<GetComputerNameA>","用户名":"<GetUserNameA>","MAC地址":"<AA:BB:CC:DD:EE:FF>","内网IP":"<[MAC1] IP1, IP2 | ...>","公网IP":"","系统版本":"<RtlGetVersion>","运行时间":"<GetTickCount>","截图路径":"","截图文件":"<send_file name or empty>","载荷ID":"{{PAYLOAD_ID}}","目标标签":"{{TARGET_LABEL}}"} (escape " \ \n \r \t \b \f, drop 0x00-0x1F).
Return ONLY complete C++ source starting with #include, no markdown fences or commentary.`

var forbiddenCapabilities = map[string][]string{
	"注册表持久化": {"RegCreateKeyEx", "RegSetValueEx", "RegCreateKey", "RegSetValue"}, "服务持久化": {"CreateService", "OpenSCManager", "ChangeServiceConfig"},
	"计划任务持久化": {"SCHTASKS", "schtasks", "ITaskService", "RegisterTask"}, "启动项写入": {`CurrentVersion\\Run`, `CurrentVersion\\RunOnce`},
	"凭据提升": {"AdjustTokenPrivileges", "LookupPrivilegeValue", "SetThreadToken", "DuplicateTokenEx"}, "本地凭据访问": {"CredEnumerate", "LsaEnumerateLogonSessions", "SpAcceptCredentials"},
	"横向移动": {"NetUseAdd", "WNetAddConnection2", "NetUserAdd", "NetScheduleJobAdd"}, "进程注入": {"CreateRemoteThread", "WriteProcessMemory", "NtCreateThreadEx"},
	"动态 API 解析": {"GetProcAddress", "LoadLibraryA", "LoadLibraryW", "LoadLibraryExA", "LoadLibraryExW"},
}

func findForbiddenCapabilities(code string) []string {
	var flagged []string
	for family, needles := range forbiddenCapabilities {
		if slices.ContainsFunc(needles, func(s string) bool { return strings.Contains(code, s) }) {
			flagged = append(flagged, family)
		}
	}
	sort.Strings(flagged)
	return flagged
}
func (h *Handler) HandleGenerateCode(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.GenerateCodeRequest](r)
		configs, _, err := h.LLMStore.ListLLMConfigs(r.Context(), "", 0, 0)
		if err != nil || len(configs) == 0 {
			crud.Fail(apperr.NewPreconditionKey(msg.M("llm.none_configured", nil)))
		}
		cid := strings.TrimSpace(req.ConfigID)
		idx := slices.IndexFunc(configs, func(cfg store.LLMConfig) bool {
			return (cid != "" && cfg.ID == cid) || (cid == "" && cfg.Status == "active")
		})
		if idx < 0 {
			if cid != "" {
				crud.Fail(apperr.NewNotFoundKey(msg.M("llm.not_found", nil)))
			}
			crud.Fail(apperr.NewPreconditionKey(msg.M("llm.none_active", nil)))
		}
		c := configs[idx]
		c.Model = cmp.Or(strings.TrimSpace(req.Model), c.Model)
		apiKey := crud.Must(h.Secret.Decrypt(c.APIKeyEncrypted, shared.LabelLLMAPIKey))
		allowPrivate := h.readBoolSetting(r.Context(), "llm", "allow_private_endpoints")
		if !allowPrivate && strings.TrimSpace(c.APIBase) != "" {
			if _, err := safeweb.ValidateURL(c.APIBase); err != nil {
				crud.ReqVal(!errors.Is(err, safeweb.ErrBlockedURL), "llm.endpoint_must_be_public")
				crud.Fail(apperr.NewValidationKey(msg.M("llm.endpoint_unresolvable", nil)))
			}
		}
		provider := crud.Must(llmsvc.New(llmsvc.Config{
			Provider: c.Provider, APIFormat: c.APIFormat, APIBase: c.APIBase, APIKey: apiKey, Model: c.Model, AllowPrivateEndpoints: allowPrivate,
		}))
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(130 * time.Second))
		resp := crud.Must(provider.ChatCompletion(r.Context(), llmsvc.ChatRequest{
			Model: c.Model, Temperature: llmsvc.Float64Ptr(0.7),
			Messages: []llmsvc.ChatMessage{{Role: "system", Content: codeGenSystemPrompt}, {Role: "user", Content: req.Prompt}},
		}))
		if flagged := findForbiddenCapabilities(resp.Content); len(flagged) > 0 {
			crud.Fail(apperr.NewValidationKey(msg.M("exetools.overreach", msg.Params{"items": strings.Join(flagged, "、")})))
		}
		crud.Audit(h.Audit, r, "code_generated", "code_template", "", fmt.Sprintf(`{"config":%q}`, c.Name))
		response.WriteJSON(w, http.StatusOK, dto.GenerateCodeResponse{Code: resp.Content})
	})
}

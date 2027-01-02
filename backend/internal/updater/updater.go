package updater

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"phishguard/internal/logutil"
	"phishguard/internal/systemstats"
	"phishguard/internal/version"
	"phishguard/pkg/safeweb"
)

const (
	ManifestFilename  = "manifest.json"
	SignatureFilename = "manifest.json.sig"
	BinaryFilename    = "binary"

	MaxPackageBytes   int64 = 160 << 20 // 160 MiB
	MaxManifestBytes  int64 = 256 << 10 // 256 KiB
	MaxSignatureBytes int64 = 4 << 10   // 4 KiB
	MaxBinaryBytes    int64 = 150 << 20 // 150 MiB

	StageTTL         = 30 * time.Minute
	maxBackupKeep    = 5
	probeTimeout     = 5 * time.Second
	onlineHTTPClient = 20 * time.Second
)

// PublicKeyBase64 can be embedded at build time via:
//   -ldflags "-X phishguard/internal/updater.PublicKeyBase64=<base64-ed25519-pubkey>"
var PublicKeyBase64 = ""

// ErrorCode classifies update validation/runtime failures for clean API mapping.
type ErrorCode string

const (
	ErrCodePubKeyNotConfigured ErrorCode = "updater.pubkey_not_configured"
	ErrCodeInvalidPubKey       ErrorCode = "updater.invalid_pubkey"
	ErrCodePubKeyLocked        ErrorCode = "updater.pubkey_locked"
	ErrCodePackageTooLarge     ErrorCode = "updater.package_too_large"
	ErrCodeInvalidArchive      ErrorCode = "updater.invalid_archive"
	ErrCodeInvalidSignature    ErrorCode = "updater.invalid_signature"
	ErrCodeInvalidManifest     ErrorCode = "updater.invalid_manifest"
	ErrCodePlatformMismatch    ErrorCode = "updater.platform_mismatch"
	ErrCodeVersionTooOld       ErrorCode = "updater.version_too_old"
	ErrCodeChecksumMismatch    ErrorCode = "updater.checksum_mismatch"
	ErrCodeProbeFailed         ErrorCode = "updater.probe_failed"
	ErrCodeSelfUpdateDisabled  ErrorCode = "updater.self_update_disabled"
	ErrCodeStageNotFound       ErrorCode = "updater.stage_not_found"
	ErrCodeDowngradeBlocked    ErrorCode = "updater.downgrade_blocked"
	ErrCodeBusy                ErrorCode = "updater.busy"
	ErrCodeOnlineCheckFailed   ErrorCode = "updater.online_check_failed"
)

type Error struct {
	Code   ErrorCode
	Detail string
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Detail)
	}
	return string(e.Code)
}

func newErr(code ErrorCode, format string, args ...any) error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...)}
}

type Manifest struct {
	Schema       int    `json:"schema"`
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	BinaryName   string `json:"binary_name,omitempty"`
	BinarySize   int64  `json:"binary_size"`
	BinarySHA256 string `json:"binary_sha256"`
	MinVersion   string `json:"min_version,omitempty"`
	BuiltAt      string `json:"built_at,omitempty"`
	Commit       string `json:"commit,omitempty"`
	Notes        string `json:"notes,omitempty"`
}

type PreflightInfo struct {
	RunningCampaigns   int   `json:"running_campaigns"`
	RunningSites       int   `json:"running_sites"`
	RunningListeners   int   `json:"running_listeners"`
	DiskAvailableBytes int64 `json:"disk_available_bytes"`
	ExecutableWritable bool  `json:"executable_writable"`
}

type StagedSummary struct {
	StageID         string        `json:"stage_id"`
	Filename        string        `json:"filename"`
	UploadedAt      string        `json:"uploaded_at"`
	ExpiresAt       string        `json:"expires_at"`
	Manifest        Manifest      `json:"manifest"`
	VersionRelation string        `json:"version_relation"` // upgrade | same | downgrade
	SignatureValid  bool          `json:"signature_valid"`
	ChecksumValid   bool          `json:"checksum_valid"`
	Preflight       PreflightInfo `json:"preflight"`
}

type BackupInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
}

type UpdateRecord struct {
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	AppliedAt   string `json:"applied_at"`
	BackupFile  string `json:"backup_file,omitempty"`
	Actor       string `json:"actor,omitempty"`
}

type StatusResponse struct {
	Current              version.Info   `json:"current"`
	StartedAt            string         `json:"started_at"`
	ExecutablePath       string         `json:"executable_path,omitempty"`
	CanSelfUpdate        bool           `json:"can_self_update"`
	DisabledReason       string         `json:"disabled_reason,omitempty"`
	PublicKeyConfigured  bool           `json:"public_key_configured"`
	PublicKeySource      string         `json:"public_key_source"` // embedded | env | setting | none
	PublicKeyFingerprint string         `json:"public_key_fingerprint,omitempty"`
	PublicKeyEditable    bool           `json:"public_key_editable"`
	PublicKey            string         `json:"public_key,omitempty"`
	ManifestURL          string         `json:"manifest_url,omitempty"`
	Staged               *StagedSummary `json:"staged,omitempty"`
	Backups              []BackupInfo   `json:"backups"`
	LastUpdate           *UpdateRecord  `json:"last_update,omitempty"`
}

type OnlineCheckResult struct {
	CurrentVersion  string   `json:"current_version"`
	LatestVersion   string   `json:"latest_version"`
	UpdateAvailable bool     `json:"update_available"`
	VersionRelation string   `json:"version_relation"`
	SignatureValid  bool     `json:"signature_valid"`
	Manifest        Manifest `json:"manifest"`
	DownloadURL     string   `json:"download_url,omitempty"`
	CheckedAt       string   `json:"checked_at"`
}

type ApplyResult struct {
	Accepted    bool         `json:"accepted"`
	FromVersion string       `json:"from_version"`
	ToVersion   string       `json:"to_version"`
	BackupFile  string       `json:"backup_file,omitempty"`
	Restarting  bool         `json:"restarting"`
	Record      UpdateRecord `json:"record"`
}

type RuntimeProbeFn func(ctx context.Context) (runningCampaigns, runningSites, runningListeners int)
type BackupDBFn func(ctx context.Context, destPath string) error
type RestartFn func(newExePath string)
type BinaryProbeFn func(ctx context.Context, binPath string) (string, error)

type stagedEntry struct {
	summary        StagedSummary
	stagedPath     string
	expiresAt      time.Time
	keyGen         uint64
	pubKey         ed25519.PublicKey
	expectedSize   int64
	expectedSHA256 string
}

type Service struct {
	mu               sync.Mutex
	dataDir          string
	startedAt        time.Time
	exePathOverride  string
	currentVersionFn func() version.Info
	settingPubKey    string
	keyGen           uint64
	manifestURL      string
	runtimeProbe     RuntimeProbeFn
	backupDB         BackupDBFn
	onRestart        RestartFn
	binaryProbe      BinaryProbeFn
	httpClient       *http.Client
	staged           *stagedEntry
	applying         bool
	writableDir      string
	writableOK       bool
	writableChecked  time.Time
}

func NewService(dataDir string) *Service {
	client := safeweb.NewClient()
	client.Timeout = onlineHTTPClient
	return &Service{
		dataDir:          strings.TrimSpace(dataDir),
		startedAt:        time.Now().UTC(),
		currentVersionFn: version.Get,
		httpClient:       client,
	}
}

func (s *Service) setExecutablePath(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exePathOverride = path
	s.writableChecked = time.Time{}
}

func (s *Service) setVersionFunc(fn func() version.Info) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn != nil {
		s.currentVersionFn = fn
	}
}

func (s *Service) SetRuntimeProbe(fn RuntimeProbeFn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runtimeProbe = fn
}

func (s *Service) SetBackupDB(fn BackupDBFn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.backupDB = fn
}

func (s *Service) SetRestartCallback(fn RestartFn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRestart = fn
}

func (s *Service) setBinaryProbe(fn BinaryProbeFn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn != nil {
		s.binaryProbe = fn
	}
}

func (s *Service) setHTTPClient(c *http.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c != nil {
		s.httpClient = c
	}
}

func (s *Service) Configure(settingPubKey, manifestURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmedKey := strings.TrimSpace(settingPubKey)
	if trimmedKey != s.settingPubKey {
		s.keyGen++
	}
	s.settingPubKey = trimmedKey
	s.manifestURL = strings.TrimSpace(manifestURL)
}

func (s *Service) resolvedExecutable() (string, error) {
	if s.exePathOverride != "" {
		return s.exePathOverride, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real, nil
	}
	return exe, nil
}

func (s *Service) resolvePublicKeyLocked() (ed25519.PublicKey, string, string, bool) {
	if raw := strings.TrimSpace(PublicKeyBase64); raw != "" {
		if pk, err := ParsePublicKey(raw); err == nil {
			return pk, "embedded", raw, false
		}
	}
	if raw := strings.TrimSpace(os.Getenv("PHISHGUARD_UPDATE_PUBKEY")); raw != "" {
		if pk, err := ParsePublicKey(raw); err == nil {
			return pk, "env", raw, false
		}
	}
	if raw := strings.TrimSpace(s.settingPubKey); raw != "" {
		if pk, err := ParsePublicKey(raw); err == nil {
			return pk, "setting", raw, true
		}
	}
	return nil, "none", "", true
}

// ParsePublicKey decodes a base64 or hex Ed25519 public key (32 bytes).
func ParsePublicKey(raw string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, newErr(ErrCodeInvalidPubKey, "public key is empty")
	}
	if len(s) == ed25519.PublicKeySize*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, newErr(ErrCodeInvalidPubKey, "expected 32-byte base64 or hex Ed25519 public key")
}

// ParsePrivateKey decodes a base64 or hex Ed25519 private key (64 bytes, or 32-byte seed).
func ParsePrivateKey(raw string) (ed25519.PrivateKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("private key is empty")
	}
	decode := func() ([]byte, bool) {
		if b, err := hex.DecodeString(s); err == nil && (len(b) == ed25519.PrivateKeySize || len(b) == ed25519.SeedSize) {
			return b, true
		}
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
			if b, err := enc.DecodeString(s); err == nil && (len(b) == ed25519.PrivateKeySize || len(b) == ed25519.SeedSize) {
				return b, true
			}
		}
		return nil, false
	}
	b, ok := decode()
	if !ok {
		return nil, errors.New("expected 64-byte private key or 32-byte seed in base64/hex")
	}
	if len(b) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(b), nil
	}
	return ed25519.PrivateKey(b), nil
}

func PublicKeyFingerprint(pk ed25519.PublicKey) string {
	if len(pk) == 0 {
		return ""
	}
	sum := sha256.Sum256(pk)
	return hex.EncodeToString(sum[:8])
}

func isRunningInContainer() bool {
	if strings.TrimSpace(os.Getenv("container")) != "" || strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST")) != "" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}

func checkDirWritable(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".phishguard-writecheck-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func (s *Service) selfUpdateCapabilityLocked(fresh bool) (exePath string, canUpdate bool, reason string) {
	exe, err := s.resolvedExecutable()
	if err != nil {
		return "", false, "executable_unresolved"
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PHISHGUARD_DISABLE_SELF_UPDATE")), "1") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("PHISHGUARD_DISABLE_SELF_UPDATE")), "true") {
		return exe, false, "env_disabled"
	}
	if s.exePathOverride == "" && isRunningInContainer() {
		return exe, false, "container"
	}
	dir := filepath.Dir(exe)
	if fresh || s.writableDir != dir || time.Since(s.writableChecked) > time.Minute {
		s.writableDir = dir
		s.writableOK = checkDirWritable(dir)
		s.writableChecked = time.Now()
	}
	if !s.writableOK {
		return exe, false, "dir_not_writable"
	}
	return exe, true, ""
}

func (s *Service) cleanupExpiredStageLocked() {
	if s.staged != nil && time.Now().After(s.staged.expiresAt) {
		_ = os.Remove(s.staged.stagedPath)
		s.staged = nil
	}
}

func (s *Service) Status() StatusResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupExpiredStageLocked()

	cur := s.currentVersionFn()
	exe, canUpdate, reason := s.selfUpdateCapabilityLocked(false)
	pk, pkSrc, pkRaw, pkEditable := s.resolvePublicKeyLocked()

	resp := StatusResponse{
		Current:              cur,
		StartedAt:            s.startedAt.Format(time.RFC3339),
		ExecutablePath:       exe,
		CanSelfUpdate:        canUpdate,
		DisabledReason:       reason,
		PublicKeyConfigured:  len(pk) > 0,
		PublicKeySource:      pkSrc,
		PublicKeyFingerprint: PublicKeyFingerprint(pk),
		PublicKeyEditable:    pkEditable,
		ManifestURL:          s.manifestURL,
		Backups:              s.listBackupsLocked(),
		LastUpdate:           s.readLastUpdateLocked(),
	}
	if pkSrc == "setting" {
		resp.PublicKey = pkRaw
	}
	if s.staged != nil {
		cp := s.staged.summary
		resp.Staged = &cp
	}
	return resp
}

func (s *Service) DiscardStage() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.staged != nil {
		_ = os.Remove(s.staged.stagedPath)
		s.staged = nil
	}
}

// CleanupStaleFiles removes leftover temporary staging files next to the
// running binary on startup.
func CleanupStaleFiles() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	exeBase := filepath.Base(exe)
	oldPrefix := exeBase + ".old"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if (strings.HasPrefix(name, ".phishguard-update-") && strings.HasSuffix(name, ".tmp")) ||
			name == oldPrefix || strings.HasPrefix(name, oldPrefix+".") {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func (s *Service) StagePackage(ctx context.Context, filename string, r io.Reader) (StagedSummary, error) {
	s.mu.Lock()
	if s.applying {
		s.mu.Unlock()
		return StagedSummary{}, newErr(ErrCodeBusy, "an update is currently being applied")
	}
	pk, _, _, _ := s.resolvePublicKeyLocked()
	if len(pk) == 0 {
		s.mu.Unlock()
		return StagedSummary{}, newErr(ErrCodePubKeyNotConfigured, "configure a trusted Ed25519 public key before staging offline updates")
	}
	pkCopy := append(ed25519.PublicKey(nil), pk...)
	keyGen := s.keyGen
	exePath, canUpdate, reason := s.selfUpdateCapabilityLocked(true)
	if !canUpdate {
		s.mu.Unlock()
		return StagedSummary{}, newErr(ErrCodeSelfUpdateDisabled, "self-update unavailable: %s", reason)
	}
	curVer := s.currentVersionFn()
	dataDir := s.dataDir
	probeFn := s.binaryProbe
	rtProbe := s.runtimeProbe
	s.mu.Unlock()

	tmpDir := filepath.Join(dataDir, "updates")
	if dataDir == "" {
		tmpDir = os.TempDir()
	}
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return StagedSummary{}, fmt.Errorf("create update temp dir: %w", err)
	}
	pkgFile, err := os.CreateTemp(tmpDir, "pkg-*.pgupdate")
	if err != nil {
		return StagedSummary{}, fmt.Errorf("create temp package file: %w", err)
	}
	pkgPath := pkgFile.Name()
	defer os.Remove(pkgPath)

	n, copyErr := io.Copy(pkgFile, io.LimitReader(r, MaxPackageBytes+1))
	closeErr := pkgFile.Close()
	if copyErr != nil {
		return StagedSummary{}, fmt.Errorf("read upload: %w", copyErr)
	}
	if closeErr != nil {
		return StagedSummary{}, fmt.Errorf("close upload: %w", closeErr)
	}
	if n > MaxPackageBytes {
		return StagedSummary{}, newErr(ErrCodePackageTooLarge, "package exceeds %d MiB limit", MaxPackageBytes>>20)
	}

	zr, manifest, binZF, err := openVerifiedUpdateArchive(pkgPath, pk)
	if err != nil {
		return StagedSummary{}, err
	}
	defer zr.Close()

	if !strings.EqualFold(manifest.OS, curVer.OS) || !strings.EqualFold(manifest.Arch, curVer.Arch) {
		return StagedSummary{}, newErr(ErrCodePlatformMismatch, "package targets %s/%s but server runs %s/%s", manifest.OS, manifest.Arch, curVer.OS, curVer.Arch)
	}
	if manifest.MinVersion != "" {
		cmpMin, err := CompareSemver(curVer.Version, manifest.MinVersion)
		if err == nil && cmpMin < 0 {
			return StagedSummary{}, newErr(ErrCodeVersionTooOld, "current version %s is older than required min_version %s", curVer.Version, manifest.MinVersion)
		}
	}

	rel := versionRelation(curVer.Version, manifest.Version)
	stageID := randomID()
	exeDir := filepath.Dir(exePath)
	stagedBinPath := filepath.Join(exeDir, fmt.Sprintf(".phishguard-update-%s.tmp", stageID))
	if err := extractAndVerifyBinary(binZF, stagedBinPath, manifest.BinarySize, manifest.BinarySHA256); err != nil {
		_ = os.Remove(stagedBinPath)
		return StagedSummary{}, err
	}
	if probeFn == nil {
		if err := verifyBinaryHeader(stagedBinPath, manifest.OS); err != nil {
			_ = os.Remove(stagedBinPath)
			return StagedSummary{}, err
		}
	}

	preflight := PreflightInfo{ExecutableWritable: checkDirWritable(exeDir)}
	if rtProbe != nil {
		preflight.RunningCampaigns, preflight.RunningSites, preflight.RunningListeners = rtProbe(ctx)
	}
	if disk, derr := systemstats.DiskSpaceForPath(exeDir); derr == nil {
		if disk.AvailableBytes > uint64(1<<62) {
			preflight.DiskAvailableBytes = 1 << 62
		} else {
			preflight.DiskAvailableBytes = int64(disk.AvailableBytes)
		}
	}

	now := time.Now().UTC()
	exp := now.Add(StageTTL)
	summary := StagedSummary{
		StageID:         stageID,
		Filename:        filepath.Base(strings.TrimSpace(filename)),
		UploadedAt:      now.Format(time.RFC3339),
		ExpiresAt:       exp.Format(time.RFC3339),
		Manifest:        manifest,
		VersionRelation: rel,
		SignatureValid:  true,
		ChecksumValid:   true,
		Preflight:       preflight,
	}

	s.mu.Lock()
	if s.applying {
		s.mu.Unlock()
		_ = os.Remove(stagedBinPath)
		return StagedSummary{}, newErr(ErrCodeBusy, "an update is currently being applied")
	}
	curPK, _, _, _ := s.resolvePublicKeyLocked()
	if s.keyGen != keyGen || len(curPK) == 0 || !bytes.Equal(curPK, pkCopy) {
		s.mu.Unlock()
		_ = os.Remove(stagedBinPath)
		return StagedSummary{}, newErr(ErrCodeInvalidSignature, "trusted public key changed during staging; please re-upload the update package")
	}
	if s.staged != nil {
		_ = os.Remove(s.staged.stagedPath)
	}
	s.staged = &stagedEntry{
		summary:        summary,
		stagedPath:     stagedBinPath,
		expiresAt:      exp,
		keyGen:         keyGen,
		pubKey:         pkCopy,
		expectedSize:   manifest.BinarySize,
		expectedSHA256: strings.ToLower(strings.TrimSpace(manifest.BinarySHA256)),
	}
	s.mu.Unlock()

	return summary, nil
}

func (s *Service) HasStage(stageID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupExpiredStageLocked()
	return s.staged != nil && s.staged.summary.StageID == strings.TrimSpace(stageID)
}

func (s *Service) Apply(ctx context.Context, stageID string, allowDowngrade bool, actor string) (ApplyResult, error) {
	s.mu.Lock()
	if s.applying {
		s.mu.Unlock()
		return ApplyResult{}, newErr(ErrCodeBusy, "an update is already in progress")
	}
	s.cleanupExpiredStageLocked()
	if s.staged == nil || s.staged.summary.StageID != strings.TrimSpace(stageID) {
		s.mu.Unlock()
		return ApplyResult{}, newErr(ErrCodeStageNotFound, "staged update not found or expired; please re-upload the package")
	}
	curPK, _, _, _ := s.resolvePublicKeyLocked()
	if s.keyGen != s.staged.keyGen || len(curPK) == 0 || !bytes.Equal(curPK, s.staged.pubKey) {
		_ = os.Remove(s.staged.stagedPath)
		s.staged = nil
		s.mu.Unlock()
		return ApplyResult{}, newErr(ErrCodeInvalidSignature, "trusted public key changed since staging; please re-upload the update package")
	}
	exePath, canUpdate, reason := s.selfUpdateCapabilityLocked(true)
	if !canUpdate {
		s.mu.Unlock()
		return ApplyResult{}, newErr(ErrCodeSelfUpdateDisabled, "self-update unavailable: %s", reason)
	}
	if s.staged.summary.VersionRelation != "upgrade" && !allowDowngrade {
		rel := s.staged.summary.VersionRelation
		s.mu.Unlock()
		return ApplyResult{}, newErr(ErrCodeDowngradeBlocked, "package version relation is %q; explicit confirmation required", rel)
	}
	entry := s.staged
	curVer := s.currentVersionFn()
	backupDB := s.backupDB
	dataDir := s.dataDir
	onRestart := s.onRestart
	probeFn := s.binaryProbe
	if probeFn == nil {
		probeFn = defaultBinaryProbe
	}
	s.applying = true
	s.mu.Unlock()

	rollbackApplying := true
	defer func() {
		if rollbackApplying {
			s.mu.Lock()
			s.applying = false
			s.mu.Unlock()
		}
	}()

	// Verify staged binary size and SHA-256 on disk immediately before probing.
	verifiedInfo, err := verifyStagedFileIntegrity(entry.stagedPath, entry.expectedSize, entry.expectedSHA256)
	if err != nil {
		s.mu.Lock()
		if s.staged == entry {
			_ = os.Remove(entry.stagedPath)
			s.staged = nil
		}
		s.mu.Unlock()
		return ApplyResult{}, err
	}

	// Execute binary self-check only during Apply (after password re-authentication).
	probeCtx, probeCancel := context.WithTimeout(ctx, probeTimeout)
	defer probeCancel()
	if _, err := probeFn(probeCtx, entry.stagedPath); err != nil {
		s.mu.Lock()
		if s.staged == entry {
			_ = os.Remove(entry.stagedPath)
			s.staged = nil
		}
		s.mu.Unlock()
		return ApplyResult{}, newErr(ErrCodeProbeFailed, "staged binary failed self-check: %v", err)
	}

	var backupFile string
	if backupDB != nil && dataDir != "" {
		backupDir := filepath.Join(dataDir, "backups")
		if err := os.MkdirAll(backupDir, 0o700); err != nil {
			return ApplyResult{}, fmt.Errorf("create backup directory: %w", err)
		}
		safeOld := sanitizeFileToken(curVer.Version)
		backupName := fmt.Sprintf("pre-update-%s-%s.db", safeOld, time.Now().UTC().Format("20060102-150405"))
		backupPath := filepath.Join(backupDir, backupName)
		if err := backupDB(ctx, backupPath); err != nil {
			return ApplyResult{}, fmt.Errorf("pre-update database backup: %w", err)
		}
		backupFile = backupName
		rotateBackups(backupDir, maxBackupKeep)
	}

	// Confirm the staged binary was not altered while backup ran; only re-hash if stat metadata changed.
	curInfo, statErr := os.Stat(entry.stagedPath)
	if statErr != nil || !curInfo.Mode().IsRegular() || curInfo.Size() != entry.expectedSize || !curInfo.ModTime().Equal(verifiedInfo.ModTime()) {
		if _, err := verifyStagedFileIntegrity(entry.stagedPath, entry.expectedSize, entry.expectedSHA256); err != nil {
			s.mu.Lock()
			if s.staged == entry {
				_ = os.Remove(entry.stagedPath)
				s.staged = nil
			}
			s.mu.Unlock()
			return ApplyResult{}, err
		}
	}

	if err := replaceBinaryAtomic(entry.stagedPath, exePath); err != nil {
		return ApplyResult{}, fmt.Errorf("replace executable: %w", err)
	}

	rec := UpdateRecord{
		FromVersion: curVer.Version,
		ToVersion:   entry.summary.Manifest.Version,
		AppliedAt:   time.Now().UTC().Format(time.RFC3339),
		BackupFile:  backupFile,
		Actor:       strings.TrimSpace(actor),
	}
	s.mu.Lock()
	s.staged = nil
	s.writeLastUpdateLocked(rec)
	rollbackApplying = false
	s.mu.Unlock()

	logutil.Infof("updater: applied %s -> %s (backup=%q, actor=%q)", rec.FromVersion, rec.ToVersion, rec.BackupFile, rec.Actor)

	if onRestart != nil {
		go func() {
			time.Sleep(350 * time.Millisecond)
			onRestart(exePath)
		}()
	}

	return ApplyResult{
		Accepted:    true,
		FromVersion: rec.FromVersion,
		ToVersion:   rec.ToVersion,
		BackupFile:  rec.BackupFile,
		Restarting:  onRestart != nil,
		Record:      rec,
	}, nil
}

// CheckOnline fetches a remote manifest JSON (and optional .sig sibling) to check
// whether a newer version is published.
func (s *Service) CheckOnline(ctx context.Context, overrideURL string) (OnlineCheckResult, error) {
	s.mu.Lock()
	u := strings.TrimSpace(overrideURL)
	if u == "" {
		u = s.manifestURL
	}
	pk, _, _, _ := s.resolvePublicKeyLocked()
	curVer := s.currentVersionFn()
	client := s.httpClient
	s.mu.Unlock()

	if u == "" {
		return OnlineCheckResult{}, newErr(ErrCodeOnlineCheckFailed, "manifest_url is not configured")
	}
	parsedURL, err := url.Parse(u)
	if err != nil || (parsedURL.Scheme != "https" && parsedURL.Scheme != "http") || parsedURL.Host == "" {
		return OnlineCheckResult{}, newErr(ErrCodeOnlineCheckFailed, "manifest_url must be a valid http:// or https:// URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return OnlineCheckResult{}, newErr(ErrCodeOnlineCheckFailed, "%v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return OnlineCheckResult{}, newErr(ErrCodeOnlineCheckFailed, "fetch manifest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return OnlineCheckResult{}, newErr(ErrCodeOnlineCheckFailed, "manifest endpoint returned HTTP %d", resp.StatusCode)
	}
	manifestBytes, err := io.ReadAll(io.LimitReader(resp.Body, MaxManifestBytes+1))
	if err != nil || int64(len(manifestBytes)) > MaxManifestBytes {
		return OnlineCheckResult{}, newErr(ErrCodeOnlineCheckFailed, "manifest response invalid or too large")
	}

	sigValid := false
	if len(pk) > 0 {
		sigURL := *parsedURL
		sigURL.Path += ".sig"
		sigURL.RawPath = ""
		sigReq, serr := http.NewRequestWithContext(ctx, http.MethodGet, sigURL.String(), nil)
		if serr == nil {
			if sigResp, derr := client.Do(sigReq); derr == nil {
				defer sigResp.Body.Close()
				if sigResp.StatusCode == http.StatusOK {
					if sigBytes, rerr := io.ReadAll(io.LimitReader(sigResp.Body, MaxSignatureBytes)); rerr == nil {
						sigValid = VerifySignature(pk, manifestBytes, sigBytes) == nil
					}
				}
			}
		}
	}

	var parsed struct {
		Manifest
		DownloadURL string `json:"download_url"`
	}
	if err := json.Unmarshal(manifestBytes, &parsed); err != nil {
		return OnlineCheckResult{}, newErr(ErrCodeInvalidManifest, "parse remote manifest: %v", err)
	}
	manifest := parsed.Manifest
	if strings.TrimSpace(manifest.Version) == "" {
		return OnlineCheckResult{}, newErr(ErrCodeInvalidManifest, "remote manifest missing version")
	}
	manifest.Version = version.Normalize(manifest.Version)
	rel := versionRelation(curVer.Version, manifest.Version)
	dlURL := strings.TrimSpace(parsed.DownloadURL)
	if !sigValid || dlURL == "" || !safeweb.ValidRedirectTarget(dlURL) {
		dlURL = ""
	}

	return OnlineCheckResult{
		CurrentVersion:  curVer.Version,
		LatestVersion:   manifest.Version,
		UpdateAvailable: rel == "upgrade",
		VersionRelation: rel,
		SignatureValid:  sigValid,
		Manifest:        manifest,
		DownloadURL:     dlURL,
		CheckedAt:       time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// PackPackage creates a signed .pgupdate archive from a compiled binary.
func PackPackage(binaryPath string, manifest Manifest, privKey ed25519.PrivateKey, outPath string) (Manifest, error) {
	if len(privKey) != ed25519.PrivateKeySize {
		return Manifest{}, errors.New("invalid Ed25519 private key length")
	}
	bf, err := os.Open(binaryPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("open binary: %w", err)
	}
	defer bf.Close()
	st, err := bf.Stat()
	if err != nil {
		return Manifest{}, fmt.Errorf("stat binary: %w", err)
	}
	if st.Size() <= 0 || st.Size() > MaxBinaryBytes {
		return Manifest{}, fmt.Errorf("binary size %d out of range", st.Size())
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return Manifest{}, err
	}
	outFile, err := os.Create(outPath)
	if err != nil {
		return Manifest{}, err
	}
	cleanupOut := true
	defer func() {
		if cleanupOut {
			_ = os.Remove(outPath)
		}
	}()
	zw := zip.NewWriter(outFile)

	// Stream the binary into the archive while computing its SHA-256 in a single read pass.
	bfh := &zip.FileHeader{Name: BinaryFilename, Method: zip.Deflate, Modified: time.Now().UTC()}
	bfh.SetMode(0o755)
	bw, err := zw.CreateHeader(bfh)
	if err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		return Manifest{}, err
	}
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(bw, h), bf)
	if err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		return Manifest{}, fmt.Errorf("pack binary: %w", err)
	}
	manifest.Schema = 1
	manifest.Version = version.Normalize(manifest.Version)
	if manifest.BinaryName == "" {
		manifest.BinaryName = filepath.Base(binaryPath)
	}
	manifest.BinarySize = written
	manifest.BinarySHA256 = hex.EncodeToString(h.Sum(nil))
	if manifest.BuiltAt == "" {
		manifest.BuiltAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := validateManifest(&manifest); err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		return Manifest{}, err
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		return Manifest{}, err
	}
	sig := ed25519.Sign(privKey, manifestBytes)
	sigText := base64.StdEncoding.EncodeToString(sig) + "\n"

	writeEntry := func(name string, data []byte, method uint16) error {
		fh := &zip.FileHeader{Name: name, Method: method, Modified: time.Now().UTC()}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := writeEntry(ManifestFilename, manifestBytes, zip.Deflate); err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		return Manifest{}, err
	}
	if err := writeEntry(SignatureFilename, []byte(sigText), zip.Store); err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		return Manifest{}, err
	}
	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		return Manifest{}, err
	}
	if err := outFile.Close(); err != nil {
		return Manifest{}, err
	}
	cleanupOut = false
	return manifest, nil
}

// openVerifiedUpdateArchive opens a .pgupdate ZIP archive, enforces strict flat
// non-symlink entry layout, verifies manifest.json.sig, and validates manifest.json.
func openVerifiedUpdateArchive(pkgPath string, pubKey ed25519.PublicKey) (*zip.ReadCloser, Manifest, *zip.File, error) {
	zr, err := zip.OpenReader(pkgPath)
	if err != nil {
		return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "not a valid ZIP archive: %v", err)
	}
	var manifestZF, sigZF, binZF *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			_ = zr.Close()
			return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "symlinks are not allowed in update archive")
		}
		clean := filepath.ToSlash(filepath.Clean(f.Name))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/") {
			_ = zr.Close()
			return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "unexpected nested path %q in archive", f.Name)
		}
		switch clean {
		case ManifestFilename:
			if manifestZF != nil {
				_ = zr.Close()
				return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "duplicate %q entry in update archive", ManifestFilename)
			}
			manifestZF = f
		case SignatureFilename:
			if sigZF != nil {
				_ = zr.Close()
				return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "duplicate %q entry in update archive", SignatureFilename)
			}
			sigZF = f
		case BinaryFilename:
			if binZF != nil {
				_ = zr.Close()
				return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "duplicate %q entry in update archive", BinaryFilename)
			}
			binZF = f
		default:
			_ = zr.Close()
			return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "unexpected entry %q in update archive", f.Name)
		}
	}
	if manifestZF == nil || sigZF == nil || binZF == nil {
		_ = zr.Close()
		return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "archive must contain manifest.json, manifest.json.sig, and binary")
	}
	manifestBytes, err := readZipBounded(manifestZF, MaxManifestBytes)
	if err != nil {
		_ = zr.Close()
		return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "read manifest.json: %v", err)
	}
	sigRaw, err := readZipBounded(sigZF, MaxSignatureBytes)
	if err != nil {
		_ = zr.Close()
		return nil, Manifest{}, nil, newErr(ErrCodeInvalidArchive, "read manifest.json.sig: %v", err)
	}
	if err := VerifySignature(pubKey, manifestBytes, sigRaw); err != nil {
		_ = zr.Close()
		return nil, Manifest{}, nil, err
	}
	var m Manifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		_ = zr.Close()
		return nil, Manifest{}, nil, newErr(ErrCodeInvalidManifest, "parse manifest.json: %v", err)
	}
	if err := validateManifest(&m); err != nil {
		_ = zr.Close()
		return nil, Manifest{}, nil, err
	}
	return zr, m, binZF, nil
}

// VerifyPackageFile verifies an offline .pgupdate archive against a public key without staging.
func VerifyPackageFile(pkgPath string, pubKey ed25519.PublicKey) (Manifest, error) {
	zr, m, bZF, err := openVerifiedUpdateArchive(pkgPath, pubKey)
	if err != nil {
		return Manifest{}, err
	}
	defer zr.Close()
	rc, err := bZF.Open()
	if err != nil {
		return Manifest{}, err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(rc, MaxBinaryBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if n != m.BinarySize || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.BinarySHA256) {
		return Manifest{}, newErr(ErrCodeChecksumMismatch, "binary size/sha256 mismatch")
	}
	return m, nil
}

func VerifySignature(pubKey ed25519.PublicKey, payload, sigRaw []byte) error {
	if len(pubKey) != ed25519.PublicKeySize {
		return newErr(ErrCodeInvalidPubKey, "invalid public key size")
	}
	trimmed := strings.TrimSpace(string(sigRaw))
	var sig []byte
	var err error
	if len(sigRaw) == ed25519.SignatureSize {
		sig = sigRaw
	} else if len(trimmed) == ed25519.SignatureSize*2 {
		sig, err = hex.DecodeString(trimmed)
	} else {
		sig, err = base64.StdEncoding.DecodeString(trimmed)
		if err != nil {
			sig, err = base64.RawStdEncoding.DecodeString(trimmed)
		}
	}
	if err != nil || len(sig) != ed25519.SignatureSize {
		return newErr(ErrCodeInvalidSignature, "malformed Ed25519 signature")
	}
	if !ed25519.Verify(pubKey, payload, sig) {
		return newErr(ErrCodeInvalidSignature, "Ed25519 signature verification failed")
	}
	return nil
}

func validateManifest(m *Manifest) error {
	if m.Schema != 1 {
		return newErr(ErrCodeInvalidManifest, "unsupported manifest schema %d", m.Schema)
	}
	m.Version = version.Normalize(m.Version)
	if _, err := parseSemver(m.Version); err != nil {
		return newErr(ErrCodeInvalidManifest, "invalid semver version %q", m.Version)
	}
	if strings.TrimSpace(m.MinVersion) != "" {
		m.MinVersion = version.Normalize(m.MinVersion)
		if _, err := parseSemver(m.MinVersion); err != nil {
			return newErr(ErrCodeInvalidManifest, "invalid semver min_version %q", m.MinVersion)
		}
	}
	m.OS = strings.ToLower(strings.TrimSpace(m.OS))
	m.Arch = strings.ToLower(strings.TrimSpace(m.Arch))
	if m.OS == "" || m.Arch == "" {
		return newErr(ErrCodeInvalidManifest, "manifest missing os/arch")
	}
	if m.BinarySize <= 0 || m.BinarySize > MaxBinaryBytes {
		return newErr(ErrCodeInvalidManifest, "invalid binary_size %d", m.BinarySize)
	}
	m.BinarySHA256 = strings.ToLower(strings.TrimSpace(m.BinarySHA256))
	if len(m.BinarySHA256) != 64 {
		return newErr(ErrCodeInvalidManifest, "invalid binary_sha256")
	}
	if _, err := hex.DecodeString(m.BinarySHA256); err != nil {
		return newErr(ErrCodeInvalidManifest, "binary_sha256 is not hex")
	}
	return nil
}

func readZipBounded(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("entry %q exceeds %d bytes limit", f.Name, limit)
	}
	return data, nil
}

func extractAndVerifyBinary(zf *zip.File, destPath string, wantSize int64, wantSHA256 string) error {
	rc, err := zf.Open()
	if err != nil {
		return newErr(ErrCodeInvalidArchive, "open binary entry: %v", err)
	}
	defer rc.Close()

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("create staged binary: %w", err)
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), io.LimitReader(rc, MaxBinaryBytes+1))
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("extract binary: %w", copyErr)
	}
	if syncErr != nil {
		return fmt.Errorf("sync binary: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close binary: %w", closeErr)
	}
	if n != wantSize {
		return newErr(ErrCodeChecksumMismatch, "binary size %d does not match manifest %d", n, wantSize)
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHash, wantSHA256) {
		return newErr(ErrCodeChecksumMismatch, "binary SHA-256 mismatch (got %s)", gotHash)
	}
	return nil
}

func verifyBinaryHeader(binPath, targetOS string) error {
	f, err := os.Open(binPath)
	if err != nil {
		return newErr(ErrCodeProbeFailed, "open staged binary: %v", err)
	}
	defer f.Close()
	var hdr [4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return newErr(ErrCodeProbeFailed, "staged binary header too short: %v", err)
	}
	switch strings.ToLower(strings.TrimSpace(targetOS)) {
	case "windows":
		if hdr[0] != 'M' || hdr[1] != 'Z' {
			return newErr(ErrCodeProbeFailed, "staged windows binary missing MZ header")
		}
	case "linux":
		if hdr != [4]byte{0x7f, 'E', 'L', 'F'} {
			return newErr(ErrCodeProbeFailed, "staged linux binary missing ELF header")
		}
	case "darwin":
		if hdr != [4]byte{0xfe, 0xed, 0xfa, 0xce} && hdr != [4]byte{0xfe, 0xed, 0xfa, 0xcf} &&
			hdr != [4]byte{0xce, 0xfa, 0xed, 0xfe} && hdr != [4]byte{0xcf, 0xfa, 0xed, 0xfe} &&
			hdr != [4]byte{0xca, 0xfe, 0xba, 0xbe} && hdr != [4]byte{0xbe, 0xba, 0xfe, 0xca} {
			return newErr(ErrCodeProbeFailed, "staged darwin binary missing Mach-O header")
		}
	}
	return nil
}

func defaultBinaryProbe(ctx context.Context, binPath string) (string, error) {
	cmd := exec.CommandContext(ctx, binPath, "-version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
	}
	text := strings.TrimSpace(string(bytes.TrimSpace(out)))
	if text == "" {
		return "", errors.New("empty version output")
	}
	return text, nil
}

type semver struct {
	major, minor, patch int
	pre                 string
}

func parseSemver(raw string) (semver, error) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V"))
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	return semver{major: maj, minor: min, patch: pat, pre: pre}, nil
}

func CompareSemver(aRaw, bRaw string) (int, error) {
	a, err := parseSemver(aRaw)
	if err != nil {
		return 0, err
	}
	b, err := parseSemver(bRaw)
	if err != nil {
		return 0, err
	}
	if a.major != b.major {
		return cmp.Compare(a.major, b.major), nil
	}
	if a.minor != b.minor {
		return cmp.Compare(a.minor, b.minor), nil
	}
	if a.patch != b.patch {
		return cmp.Compare(a.patch, b.patch), nil
	}
	switch {
	case a.pre == b.pre:
		return 0, nil
	case a.pre == "":
		return 1, nil
	case b.pre == "":
		return -1, nil
	default:
		return strings.Compare(a.pre, b.pre), nil
	}
}

func versionRelation(cur, target string) string {
	c, err := CompareSemver(target, cur)
	if err != nil {
		if strings.EqualFold(strings.TrimSpace(cur), strings.TrimSpace(target)) {
			return "same"
		}
		return "upgrade"
	}
	switch {
	case c > 0:
		return "upgrade"
	case c == 0:
		return "same"
	default:
		return "downgrade"
	}
}

func randomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func sanitizeFileToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func (s *Service) listBackupsLocked() []BackupInfo {
	if s.dataDir == "" {
		return []BackupInfo{}
	}
	dir := filepath.Join(s.dataDir, "backups")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []BackupInfo{}
	}
	out := make([]BackupInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "pre-update-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, BackupInfo{
				Name:      e.Name(),
				SizeBytes: info.Size(),
				CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func rotateBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var list []item
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "pre-update-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		if info, err := e.Info(); err == nil {
			list = append(list, item{name: e.Name(), mod: info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mod.After(list[j].mod) })
	for i := keep; i < len(list); i++ {
		_ = os.Remove(filepath.Join(dir, list[i].name))
	}
}

func verifyStagedFileIntegrity(path string, expectedSize int64, expectedSHA256 string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, newErr(ErrCodeChecksumMismatch, "open staged binary for verification: %v", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, newErr(ErrCodeChecksumMismatch, "stat staged binary: %v", err)
	}
	if !info.Mode().IsRegular() {
		return nil, newErr(ErrCodeChecksumMismatch, "staged binary is not a regular file")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, expectedSize+1))
	if err != nil {
		return nil, newErr(ErrCodeChecksumMismatch, "read staged binary: %v", err)
	}
	if n != expectedSize || info.Size() != expectedSize {
		return nil, newErr(ErrCodeChecksumMismatch, "staged binary size mismatch: got %d, want %d", n, expectedSize)
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHash, expectedSHA256) {
		return nil, newErr(ErrCodeChecksumMismatch, "staged binary SHA-256 mismatch")
	}
	return info, nil
}

func (s *Service) lastUpdatePathLocked() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "updates", "last_update.json")
}

func (s *Service) readLastUpdateLocked() *UpdateRecord {
	p := s.lastUpdatePathLocked()
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var rec UpdateRecord
	if json.Unmarshal(raw, &rec) != nil || rec.ToVersion == "" {
		return nil
	}
	return &rec
}

func (s *Service) writeLastUpdateLocked(rec UpdateRecord) {
	p := s.lastUpdatePathLocked()
	if p == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if raw, err := json.MarshalIndent(rec, "", "  "); err == nil {
		_ = os.WriteFile(p, raw, 0o600)
	}
}

// StripWaitPIDArg removes any previous -wait-pid / --wait-pid flag from os.Args[1:].
func StripWaitPIDArg(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-wait-pid" || a == "--wait-pid" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-wait-pid=") || strings.HasPrefix(a, "--wait-pid=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// TargetOSArch returns the runtime OS/Arch pair.
func TargetOSArch() (string, string) {
	return runtime.GOOS, runtime.GOARCH
}

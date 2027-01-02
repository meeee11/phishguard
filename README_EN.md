# PHISHGUARD

**Self-hosted Enterprise Phishing Drill & Security Awareness Platform**

`v2.19.0` · Go 1.25 · React 19 · Single Binary · SQLite · Zero External Runtime Dependencies

[简体中文](README.md) | **English**

> ⚠️ **AUTHORIZED USE ONLY**
> This project is strictly intended for **explicitly authorized** enterprise security awareness training, internal phishing drills, and authorized red-team assessments. Unauthorized attacks or credential harvesting are strictly prohibited. Users assume full legal and compliance responsibility.

---

## Table of Contents

- [Overview and Core Capabilities](#overview-and-core-capabilities)
- [Screenshots](#screenshots)
- [Deployment and Quick Start](#deployment-and-quick-start)
- [Architecture and Interaction Flow](#architecture-and-interaction-flow)
- [Core Engineering Designs](#core-engineering-designs)
  - [1. Organizations, People, and Immutable Roster Snapshots](#1-organizations-people-and-immutable-roster-snapshots)
  - [2. Precheck, Isolated Canary Testing, and At-Most-Once Delivery](#2-precheck-isolated-canary-testing-and-at-most-once-delivery)
  - [3. Programmable Landing Sites, Entry Links, and Strict Session Isolation](#3-programmable-landing-sites-entry-links-and-strict-session-isolation)
  - [4. Multi-Page Scenario Engine, Sandbox Autoplay, and Form Redaction](#4-multi-page-scenario-engine-sandbox-autoplay-and-form-redaction)
  - [5. Live SOC War Room, Multi-Format Reports, and Verifiable Cold Archives](#5-live-soc-war-room-multi-format-reports-and-verifiable-cold-archives)
  - [6. C++ Payload Builds, v4 Encrypted Callbacks and Telemetry Attribution](#6-c-payload-builds-v4-encrypted-callbacks-and-telemetry-attribution)
  - [7. Built-in MCP Server and Agent Skill](#7-built-in-mcp-server-and-agent-skill)
  - [8. Signed Offline Upgrades and Performance/Memory Governance](#8-signed-offline-upgrades-and-performancememory-governance)
- [Security Baseline](#security-baseline)
- [CLI Flags, Reverse Proxy, and Maintenance](#cli-flags-reverse-proxy-and-maintenance)
- [Tech Stack, Project Layout, and Testing](#tech-stack-project-layout-and-testing)
- [Documentation Index](#documentation-index)
- [Compliance and Disclaimer](#compliance-and-disclaimer)
- [License](#license)

---

## Overview and Core Capabilities

Running a serious enterprise security-awareness drill requires far more than sending a batch of emails. Teams immediately face hard engineering problems: **preventing duplicate sends, keeping historical reports intact across HR churn, filtering security-gateway prefetch noise, modeling realistic multi-step user journeys, and archiving redacted compliance evidence**.

**PHISHGUARD** packages the complete drill lifecycle into a single pure-Go binary with an embedded precompressed React 19 console (`go:embed`) and pure-Go SQLite—zero external databases or runtime services required:

| Area | Capabilities |
| :--- | :--- |
| **Audience Governance** | Nested org tree, decoupled people & email addresses, time-bounded memberships, immutable versioned rosters with diffs, snapshot-on-enroll targets, cross-drill risk profiles |
| **Templates & Multi-Page Scenarios** | React Flow visual state machine (6 page types, 4 triggers, nested boolean condition trees), zero-downtime snapshot hot-publish, in-memory sandbox with virtual-cursor autoplay, Template Hub with split live preview & gallery views |
| **Programmable Landing Sites** | Dedicated-port HTTP/HTTPS + rebindable shared domain vhost, configurable entry-link formats, **strictly isolated Cookie / URL session transport**, custom prefixes/mounts/headers/fallback, allowlisted callback capture (CORS/CSRF/OAuth), CIDR/GeoIP/time-window access fence, policy simulator, Cloudflare Quick/Named Tunnels |
| **Precheck, Canary & Delivery** | Draft schedule persistence decoupled from campaign arming, structured prechecks, **isolated pre-launch Canary test with real-time link telemetry**, at-most-once 4-stage pipeline, curated/pool batched waves, SMTP pool routing & connection reuse |
| **War Room, Reports & Archives** | 1920×1080 120fps Live SOC War Room (heartbeat-flood-immune aggregation), native PDF / self-contained HTML / Word (`.docx`) / JSON reports (strictly redacting plaintext passwords), SHA-256 verifiable ZIP cold archiving & restore |
| **C++ Payload Builder & Callbacks** | Four immutable-versioned resources (Behavior/Transport/Packaging/Recipe) with multi-file C++17 workspace IDE, `resources/` RCDATA embedding, `agent_pdf.h` & custom shared headers, L0/L1/L2 CAS cache, ECDH P-256 v4 envelopes + 3 TransportCodecs, per-callback & host telemetry views + Evidence CAS |
| **AI Ops & Self-Update** | Built-in Streamable HTTP MCP server (19 tool groups / 277 tools, `?mode=compact` discovery), companion Agent Skill, Ed25519-signed `.pgupdate` offline upgrades with automatic SQLite backup |

---

## Screenshots

> Captured from a local `v2.19.0` demo instance (`1440×900` desktop / `1920×1080` War Room), supporting light/dark themes, Cobalt Blue / Classic Indigo accents, three font scales, and Chinese/English UI switching.

**Live SOC War Room (single-viewport HUD · 120fps GPU compositing · SSE live push · hotkeys `F` fullscreen / `P` privacy mask / `M` audio / `Space` motion / `R` refresh)**

![Live SOC War Room](docs/screenshots/14-war-room.png)

| Console Dashboard | Campaign Detail (5-Node Topology, Funnel & Risk Diagnosis) |
|---|---|
| ![Dashboard](docs/screenshots/02-dashboard.png) | ![Campaign Detail](docs/screenshots/04-campaign-detail.png) |

| Payload Builder v4 (Multi-File C++17 Workspace IDE) | Beacon Telemetry Center (By-Callback View & Listeners) |
|---|---|
| ![Payload Builder v4](docs/screenshots/15-builder.png) | ![Beacon Telemetry Center](docs/screenshots/16-beacon.png) |

| Multi-Page Scenario Editor & Hot-Publish | Email Templates (Inline Subjects & Split Live Preview) |
|---|---|
| ![Scenario Editor](docs/screenshots/07-scenario-editor.png) | ![Email Templates](docs/screenshots/11-templates.png) |

| Landing Site Hosting, Entry Links & Tunnels | Allowlisted Site Callback Capture (CORS / CSRF / OAuth) |
|---|---|
| ![Landing Sites](docs/screenshots/08-sites.png) | ![Site Callback Capture](docs/screenshots/10-site-callbacks.png) |

| Campaign Management (Codes & Aggregate Metrics) | Multi-Channel Distribution Links & QR Codes |
|---|---|
| ![Campaigns](docs/screenshots/03-campaigns.png) | ![Distribution Links](docs/screenshots/13-distribution-links.png) |

| Organization Tree & Audience Governance | System Settings (MCP 19 Groups / 277 Tools / Security) |
|---|---|
| ![Organization Tree](docs/screenshots/05-organization.png) | ![System Settings](docs/screenshots/12-settings.png) |

---

## Deployment and Quick Start

### Option 1: Download Pre-Built GitHub Release Bundle (Recommended)

Download the archive for your platform from [GitHub Releases](https://github.com/meeee11/phishguard/releases) (`.zip` for Windows, `.tar.gz` for Linux `amd64`/`arm64`). Every bundle includes the single-file binary, `START-HERE.txt`, full bilingual docs (`README` & `docs/`), the MCP Agent Skill (`skills/`), and the offline password-reset script:

```bash
# Linux (amd64 / arm64)
tar xzf phishguard-v2.19.0-linux-amd64.tar.gz
cd phishguard-v2.19.0-linux-amd64
./phishguard

# Windows PowerShell (or double-click phishguard.exe inside the extracted folder)
Expand-Archive phishguard-v2.19.0-windows-amd64.zip -DestinationPath .
.\phishguard-v2.19.0-windows-amd64\phishguard.exe
```

> On first launch, PHISHGUARD initializes `data/` and prints the random admin path (`/manage-xxxx/`) and one-time initial credentials in the startup banner. On Windows, press Enter to hide the console window while keeping the server running in the background.

### Option 2: Build Single Binary from Source

Pure Go (no CGO required) with out-of-the-box cross-compilation for `linux/amd64`, `linux/arm64`, `linux/loong64`, and `windows/amd64`:

```bash
# Linux / macOS (builds and embeds frontend automatically; outputs to dist/)
bash deploy/scripts/build.sh
bash deploy/scripts/build.sh --goos linux --goarch amd64 -o dist/phishguard-linux

# Windows PowerShell
.\deploy\scripts\build.ps1
.\deploy\scripts\build.ps1 -TargetOS linux -TargetArch amd64
```

### Option 3: Docker / Docker Compose

```bash
# Full image (embeds frontend + MinGW for online EXE compilation, default TZ=Asia/Shanghai)
docker build -f deploy/Dockerfile -t phishguard .
docker run -d -p 8080:8080 -v phishguard-data:/data phishguard

# Production recommended: read-only rootfs + dropped capabilities + resource limits
docker compose -f deploy/docker-compose.yml up -d --build
```

> Pass `--target runtime-slim` when online EXE compilation is not required.

### Option 4: Local Source Development

```bash
# 1. Start the backend (initializes SQLite and prints the random admin path & initial credentials once to stderr)
cd backend && go run ./cmd/phishguard

# 2. Start the frontend console (Vite :5174 proxies /api to :8080)
cd frontend && npm install && npm run dev
```

### Run Your First Drill in 8 Steps

| Step | Web Console Action | Equivalent MCP Tools |
| :---: | :--- | :--- |
| 0 | Sign in to `http://<host>:8080/manage-xxx/` using the startup banner credentials | Enable MCP and issue a Bearer token |
| 1 | **Audience**: Build org tree → Import people via CSV and publish a roster version | `audience_prepare_roster` (or `org_units_*` / `persons_import` / `roster_version_publish`) |
| 2 | **SMTP**: Create an SMTP account or sending pool → Run non-intrusive handshake probe | `smtp_accounts_create` / `smtp_accounts_test` (`validate_only: true`) |
| 3 | **Email Templates**: Author templates using `{{.ClickURL}}` (or named `{{.ClickURL:path}}`) | `templates_create` / `templates_spam_check` |
| 4 | **Scenarios**: Compose multi-page flow → Run sandbox autoplay → Validate graph | `scenarios_create` / `scenario_pages_create` / `scenarios_validate` |
| 5 | **Landing Sites**: Bind scenario, configure entry links & session mode (Cookie / URL) + `public_url` → Start | `sites_create` / `sites_start` / `sites_simulate` / `sites_probe_url` |
| 6 | **Precheck & Canary**: Create campaign, bind roster/schedule → Pass prechecks → Send isolated Canary test to verify full chain | `campaigns_create` / `campaigns_precheck` / `campaigns_test_send` |
| 7 | **Launch & Debrief**: Start delivery → Monitor War Room & waves → Export PDF / HTML / Word reports and cold-archive | `campaigns_start` / `campaign_summary` / `campaign_debrief` / `campaigns_archive` |

---

## Architecture and Interaction Flow

PHISHGUARD strictly separates the **Management Plane** from the **Drill (Target) Plane** at runtime. Each plane runs on its own HTTP router and listener so target-side traffic can structurally never reach admin endpoints:

```text
┌───────────────────────────────────────────────────────────────────────────────┐
│ Management Plane (random /manage-<random>, dedicated listener, TLS / proxy)   │
│  ├── Embedded Web Console (React 19 / SOC War Room, live SSE, EN/ZH)          │
│  ├── Admin REST API + field-level Before→After audit + 4-channel alerts       │
│  └── Built-in MCP Server (/manage-<random>/mcp, 19 groups / 277 tools)        │
└────────────────────────────────────┬──────────────────────────────────────────┘
                                     │ SQLite (WAL reader pool + unified schema.sql + master.key + stamp)
┌────────────────────────────────────▼──────────────────────────────────────────┐
│ Drill Engine (serial per-campaign workers + pipeline + sandbox + canary)      │
│  ├── Scheduler (1 serial worker per campaign, global cap 8, versioned)        │
│  ├── Delivery Pipeline (Load → Personalize → Build EXE → Deliver)             │
│  └── SMTP Pool Routing (org routing / circuit breaker / UTC+8 daily cap)      │
└────────────────────────────────────┬──────────────────────────────────────────┘
                                     │ Port HTTP/HTTPS · Domain vhost · Cloudflare Tunnel · C2 TLS
┌────────────────────────────────────▼──────────────────────────────────────────┐
│ Drill Plane (isolated from Management Plane; zero-downtime live hot reload)   │
│  ├── Email First Hop: /o/{tok} · /r/{tok} · /qr/{tok} · Custom entry formats  │
│  ├── Strict In-Site Session: Cookie (HttpOnly sid + CSRF) OR URL param/path   │
│  ├── Policy & Extensions: CIDR / GeoIP / Time-Window · Mounts · Callbacks     │
│  └── Anti-Noise & C2: scanner/bot tagging · multi-port self-signed TLS frames │
└───────────────────────────────────────────────────────────────────────────────┘
```

### End-to-End Target Interaction Flow (Strict Cookie vs. URL Session Transport)

Email first-hop links (`click` / `qr` tokens) work with both natural entry formats (e.g., `{entry}?state={token}`, `/sso/{token}`) and classic `/r/{token}` / `/qr/{token}` in either mode. **Once exchanged for a `page` session, all in-site requests strictly follow the site's configured transport mode with zero cross-mode fallback:**

```mermaid
sequenceDiagram
    autonumber
    actor U as Target User
    participant S as Drill Plane (Landing Site / C2)
    participant F as Flow Engine & Storage (Flow / SQLite)
    participant C as Management Console (SSE / 4-Channel Alerts)

    Note over U,C: Stage 1: Email Open, First-Hop Click, or QR Scan
    U->>S: Load open pixel · GET /o/{open_token} (auto-injected before </body>)
    S->>F: SHA-256 cache/DB lookup + scanner detection, record email_opened
    F-->>C: Push live SSE open counter update
    S-->>U: 200 OK (1x1 transparent GIF, HEAD probes ignored)

    U->>S: First-hop click (natural /{entry}?state={click}, /sso/{click}, or /r/{click} / /qr/{qr})
    S->>F: IP rate limit + site ownership check + record link_clicked / qr_scanned, mint page_token
    alt Site configured in Cookie session mode
        S-->>U: 302 Found → /{entry_path} + Set-Cookie sid={page_token} (HttpOnly, SameSite=Lax)
    else Site configured in URL session mode
        S-->>U: 302 Found → /{entry_path}?{url_param}={page_token}
    end

    Note over U,C: Stage 2: Landing Page Render & Telemetry (Strict Mode Isolation)
    U->>S: Visit page · Cookie: GET /{page} (with sid cookie) / URL: GET /{page}?{param}={tok}
    S->>F: Validate page_token strictly for active mode + access_policy, create/resume FlowSession, write page_visited
    F-->>S: Render HTML-escaped variables + external /assets/_rt.<hash>.js & JSON config (zero inline tokens)
    S-->>U: 200 OK (rendered page)

    U->>S: Blur inputs/links/downloads/60s visible summary & pagehide dwell · Cookie: POST /event (same-origin) / URL: POST /event/{tok}
    S->>F: Dedicated IP rate limit + allowlisted event validation, materialize dwell_ms & core events in SQLite
    S-->>U: 204 No Content (silent uniform response, zero token oracle)

    Note over U,C: Stage 3: Form Submit, State Transitions & Live Alerts
    U->>S: Submit form · Cookie: POST /flow/submit (same-origin) / URL: POST /flow/{tok}/submit
    S->>F: Rate limit + 500ms dedup + current-page check (stale tab → drop_events) + optional password redaction + write form_submitted
    F-->>C: Push SSE + in-app notification & Feishu/WeCom/DingTalk/Webhook alerts
    F->>F: Evaluate boolean condition tree and advance FlowSession
    S-->>U: 200 JSON action directive (navigate / alert / feedback / landing / redirect / end_flow)

    opt Button Click or Auto-Timer Trigger
        U->>S: Cookie: GET /flow/trigger (same-origin) / URL: GET /flow/{tok}/trigger
        S->>F: Verify declared trigger & policy on current page, advance flow
        S-->>U: 200 JSON next action directive
    end

    opt Attachment Drill: Execute Per-Target EXE Payload
        U->>S: Encrypted callback · C2 dedicated self-signed TLS port (ECDH P-256 + HKDF + AES-256-GCM v4)
        S->>F: Transactional 64-frame seq window + persist runs/hosts/observations & HiDPI screenshots attributed to (campaign, target)
        F-->>C: Live per-callback view, host inventory, and screenshot evidence in console
    end
```

| Action | Cookie Mode Endpoint (`sid` Cookie Only) | URL Mode Endpoint (URL/Path Token Only) | Safeguards & Validation |
| :--- | :--- | :--- | :--- |
| **Email open** | `GET /o/{open_token}` | `GET /o/{open_token}` | `HEAD` probes ignored; returns `no-store` 1×1 GIF; scanner tagging |
| **First-hop click / QR** | Natural formats (`/sso/{click}`, `{entry}?state={click}`) or `/r/{click}`, `/qr/{qr}` | Same (both modes accept all first-hop forms) | Invalid/cross-site tokens return `404`; `HEAD` does not consume token; mints isolated `page_token` |
| **View landing page** | `GET /{page_path}` (reads `HttpOnly sid` cookie only) | `GET /{page_path}?{url_param}={tok}` (also `?t=`, ignores cookies) | Enforces `access_policy` & completion redirect; never inlines tokens in HTML |
| **Page telemetry** | `POST /event` (or `/event/`, same-origin + `sid` cookie) | `POST /event/{tok}` | Cross-mode paths return `404`; cross-site requests silently dropped; 16 KiB body cap |
| **Form submit** | `POST /flow/submit` (same-origin + `sid` cookie) | `POST /flow/{tok}/submit` | Cross-mode paths return `404`; cross-site `Origin`/`Sec-Fetch-Site` returns `403`; 500ms dedup & stale-page guard |
| **Button / timer trigger** | `GET /flow/trigger` (same-origin + `sid` cookie) | `GET /flow/{tok}/trigger` | Validates HTML-declared `button_click` or configured `auto_timer` on current page |
| **Asset download** | `GET /assets/{name}` (`sid` cookie + client event dedup) | `GET /assets/{name}?{param}={tok}&dl=1` | Shared 2-second client/server dedup key prevents double-counted downloads |

> All built-in route prefixes (`/o`, `/r`, `/qr`, `/flow`, `/event`, `/assets`) are customizable per site.

---

## Core Engineering Designs

### 1. Organizations, People, and Immutable Roster Snapshots

- **Organization tree (`org_units`)**: Arbitrarily nested `Company → Departments` with subtree moves/renames; blocks deletion when child units or active memberships exist.
- **Decoupled people & addresses (`persons` + `person_addresses`)**: One person may own multiple globally unique emails so address changes never fragment longitudinal risk profiles.
- **Time-bounded memberships (`org_unit_memberships`)**: Tracks `[valid_from, valid_to)` intervals to accurately attribute historical drills to the department an employee belonged to at the time.
- **Versioned rosters & snapshot-on-enroll (`roster_versions` → `campaign_targets`)**: Publishes immutable roster versions with diffs and freezes target name, email, and org path at enrollment so later HR changes never corrupt past reports.

### 2. Precheck, Isolated Canary Testing, and At-Most-Once Delivery

- **Schedule persistence ≠ arming**: Saving `scheduled_at` or `batch_schedule` in `draft` persists the plan without queuing jobs; campaigns arm only on explicit start after passing structured prechecks (blocking checks plus warnings for entry-link format mismatches, QR payload limits, private hosts, and direct-MX conflicts).
- **Isolated pre-launch Canary test**: Send live test emails to up to 10 internal addresses using dedicated `campaign_canary_*` tables with real-time SSE feedback across delivery, open, click, QR scan, page visit, download, form submit, and callback capture—**without polluting production targets or metrics**.
- **At-most-once 4-stage pipeline**: `Load → Personalize → Build EXE → Deliver`. Enforces job-level CAS + durable per-target locks; auto-retries once only on pre-wire `PreDataError` failures and never auto-retries after `DATA` hits the wire. Crashes, restarts, or faults pause the campaign automatically, leaving explicit **Retry Failed** as the sole re-entry path.
- **Batched waves & SMTP pool routing**: Supports immediate auto-chaining, scheduled starts, and manual curated/pool wave schedules (see [docs/scheduling.md](docs/scheduling.md)) with live wave-recipient inspection; SMTP pools route via `Org-unit sender → Account health (circuit breaker / UTC+8 daily_cap / rate limit) → Pool strategy`, reuse relay TLS connections (50 msgs / 30s), and provide `validate_only` handshake probes, DNS checks (SPF/DKIM/DMARC/MX), and bounce suppression.

### 3. Programmable Landing Sites, Entry Links, and Strict Session Isolation

- **Configurable entry-link formats (`entry_link`)**: Author relative URL templates per site (e.g., `default: {entry}?state={token}`, `path: /sso/{token}`), rendered automatically by `{{.ClickURL}}` / `{{.ClickURL:<format>}}` and distribution links. Click tokens use unbiased rejection-sampled 20-char Base62 codes recognized by hash on first hop without requiring brittle server parsers.
- **Strict Cookie vs. URL in-site session isolation**:
  - **Cookie mode**: Exchanges the first-hop click token for an `HttpOnly; SameSite=Lax` (`Secure` over TLS) `sid` cookie and 302-redirects to a clean URL. In-site pages, assets, `POST /<flow>/submit`, `GET /<flow>/trigger`, and `POST /<event>` accept **only** the `sid` cookie with same-origin CSRF enforcement (`Sec-Fetch-Site`, `Origin`, `Referer`), rejecting path/query token forms; session tokens never appear in HTML or JS; `proxy` pages bidirectionally isolate `sid` cookies (stripping outbound `sid` and filtering upstream `Set-Cookie: sid=...`).
  - **URL mode**: Accepts **only** configured URL parameters (`?<url_param>=` / `?t=`) and path-token endpoints, ignoring `sid` cookies and rejecting cookie-only paths.
- **Full hosting & zero-downtime hot reload**: Dedicated-port HTTP/HTTPS, live-rebindable shared domain vhost ports, custom prefixes, multi-mount sub-paths, **allowlisted callback capture** (CORS policy, body caps, auto-redaction, `?t=` attribution), CIDR / offline GeoIP / time-window access fence, side-effect-free request simulator (`POST /api/site-services/{id}/simulate`), and integrated **Cloudflare Quick / Named Tunnels**—with atomic hot reload for config and TLS certificates.
- **Anti-scanner noise reduction & hot/cold event tiering**: Aho-Corasick DFA flags mail security gateways, URL sandboxes, and IM link-preview bots, logging blocked/invalid hits to `drop_events`; events older than 90 days post-completion batch-migrate to `campaign_events_archive` with transparent `UNION` queries.

### 4. Multi-Page Scenario Engine, Sandbox Autoplay, and Form Redaction

- **Visual state-machine authoring**: React Flow graph editor supporting 6 page types (`form`, `static`, `redirect`, `delay`, `external`, `proxy`), 4 triggers (`form_submit`, `button_click`, `auto_timer`, `page_load`), nested boolean condition trees, 7 actions, `visited_or_current` / `current_only` / `open` access policies, and `completion_path` routing.
- **External content-addressed client runtime (`/assets/_rt.<hash>.js`)**: Authors write plain HTML forms and links without custom tracking scripts; the backend serves `runtime.js` as a cacheable immutable asset and injects only a compact JSON config (verified by live Vitest/jsdom execution tests). Telemetry pauses while the tab is hidden and folds active dwell time (`dwell_ms`, surfaced in target records and CSV exports) on pagehide, submit, or 60s intervals, paired with visual in-page tracking rule scanning in the editor.
- **In-memory sandbox autoplay + snapshot hot-publish**: Static graph validation blocks broken edges; immutable snapshots (`scenario_published_snapshots`) allow zero-downtime hot-publishing; the in-memory sandbox supports **virtual-cursor autoplay** (under strict CSP SHA-256 hash), live tracking-rule inspection, and collapsible split live preview & gallery views across Templates, Scenarios, and Template Hub.
- **Custom form capture & optional server-side password redaction**: Captures arbitrary field names with By-Target and By-Submission views, per-field reveal toggles, and optional campaign/page `redact_passwords` switches (off by default; when enabled, replaces passwords with `[REDACTED:len=N]` in both client and server before persistence).

### 5. Live SOC War Room, Multi-Format Reports, and Verifiable Cold Archives

- **Live SOC War Room**: 1920×1080 single-viewport HUD combining a 0–100 Orbital Threat Reactor, 6-stage kill-chain conduit, spline pulse waveform, department risk leaderboard, offline `ip2region` geo hotspots, and privacy-masked live threat feed; runs GPU-composited at 120fps with background-tab pause and heartbeat-flood-immune backend aggregation over 9 core signal events.
- **Quad-format native reports**: Single-source generation of **PDF**, **standalone HTML** (previewable inline in a sandboxed console iframe), **Word (`.docx`, pure-Go OOXML)**, and **JSON** with charts, link/download hotspot rankings, and ATT&CK mappings—strictly hiding plaintext password fields.
- **Verifiable cold archives**: One-click ZIP archive containing `manifest.json`, PDF report, per-table CSVs, evidence files, and per-file SHA-256 checksums, followed by heavy-table pruning and `VACUUM`; supports ZIP-bomb-hardened restore while keeping historical tracking tokens revoked.

### 6. C++ Payload Builds, v4 Encrypted Callbacks and Telemetry Attribution

- **Four resources**: BehaviorProfile (C++17 `custom_source` + optional immutable multi-file **workspace `files`** and allowlisted **`compile`** options compiled with MinGW-w64), TransportProfile (POST/PUT, path/headers/UA, `raw|json_b64|form_b64` codecs and retry policy, with read-only `@v1` built-in presets), PackagingProfile (EXE/LNK/ZIP delivery trees, AES-256 fixed/per-target passwords, icon/resources/manifest/version/signature metadata) and BuildRecipe (sole Arch owner resolving latest or pinned revisions with 3-step onboarding & presets); unified immutable revisions, diff, restore and optimistic locking.
- **Multi-file workspace IDE & runtime headers**: Browse/edit/upload workspace trees in the console; files outside `resources/` stage to the compile directory (multi-`.cpp`, `.a` static libs, `.rc` via `windres`); files under `resources/` embed as PE `RT_RCDATA` exposed by auto-generated `agent_workspace.h` (`agentws::read` / `drop_temp`) alongside opt-in **`agent_pdf.h`** (`agentpdf::open_workspace` / `open_relative` with Explorer fallback) and custom shared headers (`/api/builder/headers`). Editing `resources/` bytes only invalidates L1 (`compile_ms == 0`).
- **Fixed runtime headers and three-tier content-addressed cache**: L0 keyed by source/workspace code/headers/compile options/toolchain fingerprint, L1 PE appearance + `resources/` packaged base, L2 per-target in-memory 256 KiB `AGENTCFG` ConfigBlock injection + signature + checksum + delivery packaging; transport/endpoint/key/`resources/` changes hit L0/L1 with `compile_ms == 0`; read-only build plan previews cache tiers and historical p50 timings.
- **Fixed v4 encrypted callbacks & per-callback telemetry**: Outer `0x04` envelopes use ECDH P-256 + HKDF-SHA256 + AES-256-GCM with full-header AAD, three TransportCodecs with 12/16 MiB limits, transactional 64-frame sliding sequence window, `agent_win.h` Per-Monitor HiDPI full-screen JPEG capture, `.json` evidence + SSE live push, server-side HostResolver, Evidence CAS refcounts/pin/quota GC, and both By-Callback (`GET /api/telemetry/runs/{id}`) and By-Host paginated views.
- **AI generation and migration**: `POST /api/builder/generate-source` generates C++ behavior source; `POST /api/builder/ai/draft` injects Schema + one automatic repair pass for transport/packaging/recipe; SQLite v4–v7 migrations ship zero-write preflight, hot backup, wire/pkg hash dedupe, and shared runtime headers.

### 7. Built-in MCP Server and Agent Skill

PHISHGUARD embeds a Streamable HTTP + JSON-RPC 2.0 **MCP server** (supporting `2025-06-18` / `2025-03-26` / `2024-11-05`, `19 tool groups / 277 tools`, plus Resources & Prompts):

- **Compact discovery & strict scoping**: `?mode=compact` exposes up to 6 high-signal entrypoints with bilingual EN/ZH ranked search and smart schema elision (~97% token reduction); `?groups=...` can only narrow server-enabled groups.
- **Guardrails**: Disabled by default; supports read-only tokens; global `allow_sending` defaults to off (restricting AI to drafts, prechecks, and `validate_only` probes); destructive tools require `confirm: true`; mutating tools accept `command_id` idempotency keys; `Origin` header verification defends against DNS rebinding; host infrastructure boundaries (MCP toggle, private-network flags, ACME, trusted proxies, vhost ports, compiler paths) are console-only; audited as `admin via mcp:<token-name>`.

```jsonc
{
  "mcpServers": {
    "phishguard": {
      "type": "http",
      "url": "http://127.0.0.1:8080/manage-xxxx/mcp?mode=compact",
      "headers": { "Authorization": "Bearer <plaintext-token-shown-on-creation>" }
    }
  }
}
```

Companion resources: [skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) · [skills/README.md](skills/README.md) · [docs/agent-setup.md](docs/agent-setup.md) · [docs/mcp.md](docs/mcp.md)

### 8. Signed Offline Upgrades and Performance/Memory Governance

- **Signed offline upgrades (`.pgupdate`)**: Bundled `cmd/packupdate` generates Ed25519 signing keys, packages binaries, and verifies `.pgupdate` artifacts. Under **Settings → System Update**, the server verifies Ed25519 signatures, version/OS/arch compatibility, and binary SHA-256, creates an automatic consistent SQLite backup, performs an atomic binary swap, and hands off cleanly via `-wait-pid`.
- **Full-stack performance & low-RSS architecture**:

| Layer | Key Mechanisms |
| :--- | :--- |
| **SQLite & storage** | Separated WAL reader pool (`max(4, min(8, NumCPU))`, `16/6 MiB` page cache, ~40–64 MiB steady-state RSS), 512 global + per-tx `stmtCache`, unified `schema.sql` + `schema_stamp` guard, 8 ms micro-batched async writer |
| **Zero-heap I/O & memory cap** | Offline `ip2region` via 512 KiB VectorIndex + `file.ReadAt` (eliminating ~118 MiB heap pinning); streaming `sfnt.ParseReaderAt` fonts; 48 MiB LRU EXE base cap; default `GOMEMLIMIT=512MiB` (`PHISHGUARD_MEM_LIMIT`) |
| **Ingress & management hot paths** | Sharded rate limiters, Aho-Corasick DFA scanner detection, positive+negative token cache, pooled Gzip-4 HTML, ETag-before-disk assets, `singleflight` War Room/Dashboard read cache, O(1)-RAM streaming CSV exports |
| **Zero-heap precompressed SPA** | Vite 8 (Rolldown) chunking with build-time `.br`/`.gz` precompression streamed directly from `embed.FS` `.rodata` (0 MiB heap copy); GPU-composited War Room with hidden-tab pause & virtual scrolling |

---

## Security Baseline

| Dimension | Implementation |
| :--- | :--- |
| **Management hardening & compliance** | Random `/manage-<random>` path, one-time initial credentials printed to stderr only, mandatory login authorization checkbox & built-in bilingual legal modals, dual IP + account login rate limits, strict CSP (SHA-256 script hashes), `X-Frame-Options`, native TLS (auto `Secure` cookies & HSTS) |
| **In-site session & CSRF** | Zero inline tokens in HTML; Cookie mode enforces `HttpOnly; SameSite=Lax` + `Sec-Fetch-Site`/`Origin`/`Referer` same-origin checks and strict isolation from URL mode |
| **Outbound SSRF defense (`safeweb`)** | Shared dial-time DNS re-resolution validator across webhooks, reverse proxies, and alerts—blocking DNS rebinding, loopback, private ranges, cloud metadata, CGNAT, NAT64, and IPv4-mapped IPv6 (LLM & payload connectivity probes allow intranet labs by default and can be toggled to public-only) |
| **Secrets & master key** | SMTP passwords, LLM keys, DKIM private keys, webhook secrets, and Cloudflare Named Tunnel tokens encrypted at rest via `master.key` (AES-256-GCM); offline `phishguard rotate-master-key` rotates and re-verifies all secrets atomically |
| **Proxy trust & time model** | Forwarded headers untrusted by default (`X-Forwarded-For` honored only for explicit `-trusted-proxies` / System Settings CIDRs); all stored timestamps and schedules are UTC epoch milliseconds; UI and daily quota resets default to `Asia/Shanghai` (`timezone` in `data/config.toml`) |
| **Retention & auditing** | Auto-cleanup and password redaction default to off; CSV exports escape formula-injection prefixes; field-level audit logs capture site and drill configuration changes |

---

## CLI Flags, Reverse Proxy, and Maintenance

### CLI Entrypoints

```text
phishguard [-addr 0.0.0.0:8080] [-data-dir data] [-db-path ""] [-dev]
         [-log-level info] [-trusted-proxies ""] [-tls-cert ""] [-tls-key ""] [-version]
phishguard version
phishguard rotate-master-key --data-dir <data-dir>

# Signed offline .pgupdate packaging & verification tool
go run ./cmd/packupdate -gen-key
go run ./cmd/packupdate -binary <phishguard-binary> -priv-key <private-key> -out phishguard.pgupdate
go run ./cmd/packupdate -verify phishguard.pgupdate -pub-key <public-key>
```

| Flag / Env Var | Default | Description |
| :--- | :--- | :--- |
| `-addr` | `0.0.0.0:8080` | Management plane listen address |
| `-data-dir` | `data` | Runtime data directory (DB, `master.key`, attachments, evidence, archives, certs, GeoIP, rotating logs) |
| `-db-path` | `<data-dir>/phishguard.db` | Custom SQLite file path |
| `-dev` | `false` | Development mode (disables embedded frontend) |
| `-log-level` | `info` | Log level: `debug` / `info` / `warn` / `error` |
| `-trusted-proxies` | empty | Trusted reverse proxy IP/CIDR list (System Settings takes precedence when set) |
| `-tls-cert` / `-tls-key` | empty | Management plane native TLS certificate and private key (must be paired) |
| `-version` / `version` | `false` | Print version, commit, build time, and platform info, then exit |
| `PHISHGUARD_MEM_LIMIT` | `512MiB` | Go runtime soft memory limit (respects `GOMEMLIMIT`; accepts `512MiB`, `1GiB`, or `off`) |

### Nginx Reverse Proxy Reference

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Host $host;
}
```

### Password Maintenance, Backups, and Upgrades

- **Online password change**: Sidebar footer → **Change Password** (`POST /api/auth/change-password`), revoking all other sessions; intentionally omitted from MCP.
- **Offline emergency reset**: Zero-dependency Python 3 script (requires stopping the server by default and auto-backs up SQLite):
  ```bash
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --confirm-stopped
  # Online mode (existing cached sessions may remain valid for up to 30 seconds):
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --online
  ```
- **Backups & upgrades**: `data/` contains `phishguard.db`, `master.key`, `config.toml`, `attachments/`, `evidence/`, `archives/`, `site_assets/`, `certs/`, `geoip/`, and `tools/`. Download consistent snapshots under **Settings → Runtime Overview** or apply signed `.pgupdate` packages under **Settings → System Update**; the database is initialized from a single unified `schema.sql` guarded by `schema_stamp` integrity verification (see [docs/backup-restore.md](docs/backup-restore.md)).

---

## Tech Stack, Project Layout, and Testing

| Layer | Core Technologies |
| :--- | :--- |
| **Backend** | Go 1.25 · Standard library `net/http` · Pure-Go SQLite (`modernc.org/sqlite`) |
| **Frontend (`frontend`)** | React 19 · TypeScript 6 · Vite 8 (Rolldown) · Tailwind CSS 4 · TanStack Query / Table · Radix UI · React Router 7 · React Flow · CodeMirror 6 · Zero-dependency SVG charts |
| **Packaging & Contracts** | `go:embed` single binary · Root `VERSION` single source of truth · `cmd/genapitypes` Go-to-TypeScript contract generator |

```text
├── VERSION                    # Single source of truth for monorepo version
├── LICENSE                    # GNU AGPL-3.0 license
├── SECURITY.md                # Vulnerability reporting & authorized-use boundaries
├── backend/
│   ├── cmd/phishguard/          # Server CLI (including version / rotate-master-key)
│   ├── cmd/genapitypes/       # Go wire types → TypeScript contract generator
│   ├── cmd/packupdate/        # Ed25519-signed .pgupdate packager & verifier
│   ├── internal/
│   │   ├── api/               # Admin router, middleware, DTOs & resource handlers
│   │   ├── mcp/               # Built-in MCP (JSON-RPC, 19 groups / 277 tools, compact discovery)
│   │   ├── service/           # campaign / mailer / sitehost / flow (incl. embedded runtime.js) /
│   │   │                      #   notification / events / llm
│   │   ├── payload/           # model / proto / build (workspace compile, L0/L1 CAS, AGENTCFG & agent_workspace.h)
│   │   ├── telemetry/         # v4 callback ingestion, HostResolver & Evidence CAS
│   │   ├── store/             # SQLite layer (WAL reader pool + tx stmtCache + unified schema.sql & stamp guard)
│   │   ├── updater/           # Signed offline update verification, backup & atomic swap
│   │   ├── domain/            # Domain models and state invariants
│   │   ├── frontend/          # go:embed precompressed (.br/.gz) zero-heap SPA serving
│   │   └── astcheck/ auth/ builtin/ config/ crypto/ csvutil/ geoip/ guard/ peutil/ redact/ report/ secret/ version/
│   └── pkg/                   # i18n, validator, safeweb, apperr, proxytrust, qrcode…
├── frontend/src/              # Embedded console (modules, design system, generated contracts, i18n, Vitest)
├── skills/                    # AI client Agent Skill (phishguard-mcp-ops)
├── deploy/                    # Dockerfile, compose, build/test/password/version-sync scripts
└── docs/                      # Operations, scheduling, MCP, API & architecture docs
```

### Running Tests

```bash
# Full backend tests & static checks (version lockstep, routes, contract freshness, AST guards, scheduler/session/sandbox/archive)
cd backend && go test ./... && go vet ./...

# Frontend full guard suite (typecheck + ESLint + dead-exports + Vitest incl. flow/runtime.js tests + build)
cd frontend && npm run typecheck && npm run lint && npm run check:dead-exports && npm test && npm run build

# Convenience scripts
bash deploy/scripts/test.sh && bash deploy/scripts/test-frontend.sh
# Windows PowerShell: .\deploy\scripts\test.ps1 and .\deploy\scripts\test-frontend.ps1
```

---

## Documentation Index

> Note: Detailed reference documents in `docs/` are primarily authored in Chinese.

| Document | Contents |
| :--- | :--- |
| [docs/README.md](docs/README.md) | Documentation index and recommended LLM reading order |
| [docs/scheduling.md](docs/scheduling.md) | Delivery & scheduling semantics (waves, anti-duplicate locks, pause/resume, reschedule isolation, crash recovery) |
| [docs/mcp.md](docs/mcp.md) | MCP endpoint, token scopes, call statistics, tool groups, and error contracts |
| [docs/agent-setup.md](docs/agent-setup.md) | Executable playbook for AI agents bootstrapping an instance from scratch |
| [skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) | Standardized Agent Skill (7-step drill SOP and guardrails) |
| [docs/api-contract.md](docs/api-contract.md) | HTTP API conventions (RFC 9457 problem details, idempotency keys, optimistic locking) |
| [docs/backup-restore.md](docs/backup-restore.md) | Backup, restore, migration, and cold-archive bundle specification |
| [docs/architecture-i18n-and-time.md](docs/architecture-i18n-and-time.md) | Architecture conventions, bilingual i18n, default UTC+8 time model, and contract generation |
| [docs/agent-builder.md](docs/agent-builder.md) | C++ payload builder, v4 encrypted callback protocol, telemetry and delivery configuration |
| [CHANGELOG.md](CHANGELOG.md) | Release changelog |
| [SECURITY.md](SECURITY.md) | Security policy, vulnerability reporting, and deployment security baseline |

---

## Compliance and Disclaimer

PHISHGUARD is a dual-use security awareness and phishing simulation platform—comparable in purpose to GoPhish—intended **solely for explicitly authorized** enterprise security training, internal phishing drills, red-team exercises, and security research.

Before deploying or operating this software, you must confirm and comply with the following terms:

- **Prior written authorization**: Only run simulations against systems, domains, and personnel for which you hold **explicit prior written authorization** from the target organization.
- **Legal compliance**: Strictly obey all applicable cybersecurity, data protection, privacy, and anti-fraud laws in your jurisdiction.
- **Internal sign-off & minimal impact**: Complete internal compliance approvals (Security, Legal, HR) prior to every drill, safeguard collected drill data, and never use this software for unauthorized attacks, credential theft, or malicious distribution.
- **Use at your own risk**: This software is provided **"AS IS"** without warranty of any kind, express or implied. Users bear sole legal responsibility for any unauthorized use, misconfiguration, misuse, or direct/indirect damages; the authors and contributors assume zero liability.

To report security vulnerabilities, please refer to [SECURITY.md](SECURITY.md).

---

## Contributors

Thanks to all developers contributing to PHISHGUARD (see [GitHub Contributors](https://github.com/meeee11/phishguard/graphs/contributors)):

- [@meeee11](https://github.com/meeee11)
- [@liuzx012](https://github.com/liuzx012)

---

## License

Copyright © 2026 `meeee11`.

This project is licensed under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)**.

- You are free to use, study, modify, and distribute this software.
- If you distribute modified versions—or make a modified version accessible to users over a network as a hosted service (SaaS)—you must release the corresponding source code under AGPL-3.0 and retain all copyright and license notices.
- See the root [LICENSE](LICENSE) file for the full license text.

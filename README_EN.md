<div align="center">

<img src="docs/screenshots/phishguard-icon.svg" alt="PHISHGUARD" width="60" height="60" />

<h1>PHISHGUARD</h1>

<p><strong>Self-Hosted, Single-Binary Enterprise Phishing Drill &amp; Security Awareness Platform</strong></p>

<p><em>One platform spanning audience governance, multi-page scenarios, controlled delivery, live SOC War Room, C++ payload builds &amp; verifiable archives</em></p>

<p>
  <img src="https://img.shields.io/badge/Platform-Linux%20%C2%B7%20Windows%20%C2%B7%20Docker-2563EB?style=flat-square&labelColor=3F3F46" alt="Platform" />
  <a href="https://github.com/meeee11/phishguard/releases"><img src="https://img.shields.io/badge/Version-v2.20.0-0D9488?style=flat-square&labelColor=3F3F46" alt="Version" /></a>
  <img src="https://img.shields.io/badge/Stack-Go%201.25%20%7C%20React%2019%20%7C%20SQLite-0F766E?style=flat-square&labelColor=3F3F46" alt="Stack" />
  <img src="https://img.shields.io/badge/MCP-123%20Tools%20%7C%20AI%20Copilot-7C3AED?style=flat-square&labelColor=3F3F46" alt="MCP" />
  <br />
  <img src="https://img.shields.io/badge/Security-Self--Hosted%20%7C%20AES--256--GCM%20%7C%20ECDH%20P--256%20%7C%20Ed25519-1E293B?style=flat-square&labelColor=3F3F46" alt="Security" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-AGPL--3.0-334155?style=flat-square&labelColor=3F3F46" alt="License" /></a>
</p>

<p>
  <a href="README.md">简体中文</a> &nbsp;·&nbsp;
  <strong>English</strong> &nbsp;·&nbsp;
  <a href="#deployment--quick-start">Quick Start</a> &nbsp;·&nbsp;
  <a href="#screenshots">Screenshots</a> &nbsp;·&nbsp;
  <a href="#architecture--interaction-flow">Architecture</a> &nbsp;·&nbsp;
  <a href="https://github.com/meeee11/phishguard/releases">GitHub Releases</a>
</p>

<br />

<img src="docs/screenshots/01-dashboard.png" alt="PHISHGUARD Console Dashboard" width="92%" />

</div>

<br />

> [!IMPORTANT]
> **AUTHORIZED USE ONLY**
> This project is strictly intended for **explicitly authorized** enterprise security awareness training, internal phishing drills, and authorized red-team assessments. Unauthorized phishing, credential harvesting, or malware distribution is strictly prohibited. Users assume full legal and compliance responsibility.

<details>
<summary><strong>Table of Contents</strong></summary>

- [Overview & Core Capabilities](#overview--core-capabilities)
- [Screenshots](#screenshots)
- [Deployment & Quick Start](#deployment--quick-start)
- [Architecture & Interaction Flow](#architecture--interaction-flow)
- [Core Engineering Designs](#core-engineering-designs)
  - [1. Org Tree, People Directory & Drill Rosters](#1-org-tree-people-directory--drill-rosters)
  - [2. Precheck, Sender Pool Routing & At-Most-Once Delivery](#2-precheck-sender-pool-routing--at-most-once-delivery)
  - [3. Programmable Landing Sites, Entry Links & Strict Session Isolation](#3-programmable-landing-sites-entry-links--strict-session-isolation)
  - [4. Multi-Page Scenario Engine, Sandbox Autoplay & Password Redaction](#4-multi-page-scenario-engine-sandbox-autoplay--password-redaction)
  - [5. Live SOC War Room, Multi-Format Reports & Verifiable Cold Archives](#5-live-soc-war-room-multi-format-reports--verifiable-cold-archives)
  - [6. C++ Payload Builder, Encrypted Callbacks & Telemetry Attribution](#6-c-payload-builder-encrypted-callbacks--telemetry-attribution)
  - [7. Unified Ban Lists, Per-Channel Event Webhooks & Interception Logs](#7-unified-ban-lists-per-channel-event-webhooks--interception-logs)
  - [8. Global AI Copilot, Built-in MCP Server & Signed Offline Upgrades](#8-global-ai-copilot-built-in-mcp-server--signed-offline-upgrades)
- [Security Baseline](#security-baseline)
- [CLI Flags, Reverse Proxy & Maintenance](#cli-flags-reverse-proxy--maintenance)
- [Tech Stack, Project Layout & Testing](#tech-stack-project-layout--testing)
- [Documentation Index](#documentation-index)
- [Compliance & Disclaimer](#compliance--disclaimer)
- [License](#license)

</details>

---

## Overview & Core Capabilities

Running a serious enterprise security-awareness program takes far more than sending emails. Real deployments must solve **at-most-once delivery guarantees, preserving historical reports across HR churn, filtering security-gateway prefetch scanners, modeling multi-step interaction flows, and archiving redacted compliance evidence**.

**PHISHGUARD** ships the entire drill lifecycle inside a single pure-Go binary with an embedded precompressed React 19 console (`go:embed`) and pure-Go SQLite—zero external databases or middleware required:

| Area | Capabilities |
| :--- | :--- |
| **Audience Governance** | Nested org tree (company → department), decoupled people & multiple email addresses, time-bounded memberships, flat reusable **Drill Rosters** (import by department, search, CSV export), snapshot-on-enroll targets, cross-drill person & department risk profiles |
| **Templates & Multi-Page Scenarios** | React Flow visual state machine (6 page types / 4 triggers / nested boolean condition trees), zero-downtime immutable snapshot hot-publish, in-memory sandbox with virtual-cursor autoplay, Template Hub with split live preview, `.pgbundle` portable drill bundles |
| **Programmable Landing Sites** | Dedicated-port HTTP/HTTPS + configurable shared domain vhost, programmable entry-link formats, strictly isolated Cookie / URL session transport, custom prefixes/static mounts/headers/fallback, allowlisted callback capture (CORS/CSRF/OAuth), CIDR/GeoIP/time-window access fence, policy simulator, Cloudflare Tunnel |
| **Mail Delivery & Scheduling** | Draft schedule persistence decoupled from arming, structured prechecks, at-most-once delivery pipeline, immediate/scheduled/multi-wave batches (curated or pool), SMTP sender pools (round-robin/weighted/failover) with strictly isolated org-unit sender routes, physical per-account rate guardrails, relay connection reuse |
| **War Room, Reports & Archives** | 1920×1080 120fps Live SOC War Room (SSE live stream), native PDF / self-contained HTML / Word (`.docx`) / JSON / SVG reports (strictly redacting plaintext passwords), SHA-256 verifiable ZIP cold archives & one-click restore |
| **Payload Builder & Callbacks** | 4 immutable-versioned resource kinds (Behavior / Transport / Packaging / Recipe), multi-file C++17 workspace IDE, `resources/` `RT_RCDATA` embedding, `agent_pdf.h` & custom shared headers, L0/L1/L2 content-addressed cache, ECDH P-256 encrypted envelopes + 3 TransportCodecs, host & per-callback telemetry views + Evidence CAS |
| **Security & Alerting** | Unified **Banned IPs** (IPv4/IPv6/CIDR, temporary or permanent, auto + manual) & **Banned Emails** (`banned_emails`, auto 5xx hard-bounce + manual, dual enforcement skipping sends & dropping forms/C2), rate-limit auto-bans & scanner UA filters, Audit & Interception Logs, **per-channel Webhook event filtering across 6 events (including opt-in real-time link clicks)** |
| **AI Ops & Self-Update** | Context-aware Global AI Copilot (`Ctrl/Cmd+I`, 41-tool 3-tier fail-closed policy), built-in Streamable HTTP MCP server (**8 tool groups / 123 tools**, `?mode=compact` discovery), companion Agent Skill, Ed25519-signed `.pgupdate` offline upgrades |

---

## Screenshots

> Captured from a `v2.20.0` demo instance (`1440×900` @ 1.5× desktop / `1920×1080` War Room), supporting light/dark/system themes, **Teal / Cobalt / Indigo** accents, three font scales, and Chinese/English UI switching.

**Live SOC War Room (single-viewport HUD · 120fps GPU compositing · SSE live push · Campus GeoIP · hotkeys `F` fullscreen / `P` privacy mask / `M` audio / `Space` motion / `R` refresh)**

![Live SOC War Room](docs/screenshots/02-war-room.png)

**Campaign Detail (5-Node Health Topology, 6-Stage Conversion Funnel & Risk Posture Diagnosis)**

![Campaign Detail](docs/screenshots/03-campaign-detail.png)

| Multi-Page Scenario State Machine (React Flow & Hot-Publish) | Email Templates & Split Live Preview (Variable & Link Tracking) |
|---|---|
| ![Scenario Flow Editor](docs/screenshots/04-scenario-flow.png) | ![Email Templates Studio](docs/screenshots/05-templates-studio.png) |

| Programmable Landing Sites (Live Event Timeline, Tunnel & Reverse Proxy) | Allowlisted Callback Capture (OAuth / CORS / CSRF Rules & Redaction) |
|---|---|
| ![Programmable Landing Site](docs/screenshots/06-sites-programmable.png) | ![Site Callback Capture](docs/screenshots/07-site-callbacks.png) |

| Payload Builder (Multi-File C++17 Workspace IDE, RT_RCDATA PDF & Compiler Flags) | Encrypted Callback Manager (TLS Listeners, Online Hosts & Target Attribution) |
|---|---|
| ![Payload Builder IDE](docs/screenshots/08-builder-ide.png) | ![Beacon Telemetry](docs/screenshots/09-beacon-telemetry.png) |

| Org Tree, People Directory & Drill Rosters (Point-in-Time History) | Built-in Streamable HTTP MCP Server (8 Groups / 123 Tools & Live Stats) |
|---|---|
| ![Organization Tree](docs/screenshots/10-organization.png) | ![Built-in MCP Server & AI Governance](docs/screenshots/11-ai-mcp.png) |

---

## Deployment & Quick Start

### Option 1: Pre-Built GitHub Release Bundle (Recommended)

Download the archive for your platform from [GitHub Releases](https://github.com/meeee11/phishguard/releases) (`.zip` for Windows, `.tar.gz` for Linux `amd64`/`arm64`). Each bundle includes the single-file binary, `START-HERE.txt`, full bilingual docs (`README` / `docs/`), the MCP Agent Skill (`skills/`), and the offline password-reset script:

```bash
# Linux (amd64 / arm64)
tar xzf phishguard-v2.20.0-linux-amd64.tar.gz
cd phishguard-v2.20.0-linux-amd64
./phishguard

# Windows PowerShell (or double-click phishguard.exe inside the extracted folder)
Expand-Archive phishguard-v2.20.0-windows-amd64.zip -DestinationPath .
.\phishguard-v2.20.0-windows-amd64\phishguard.exe
```

> On first launch, PHISHGUARD initializes `data/` (`config.toml`, `master.key`, `phishguard.db`) and prints the random admin path (`/manage-<hex>/`) and one-time admin credentials in the startup banner. On Windows, press Enter to hide the console window while keeping the service running in the background.

### Option 2: Build Single Binary from Source

Pure Go (`CGO_ENABLED=0`, no CGO required) with cross-compilation for `linux/amd64`, `linux/arm64`, `windows/amd64`, and more:

```bash
# Linux / macOS (builds & embeds frontend automatically; outputs to dist/)
bash deploy/scripts/build.sh
bash deploy/scripts/build.sh --goos linux --goarch amd64 -o dist/phishguard-linux

# Windows PowerShell
.\deploy\scripts\build.ps1
.\deploy\scripts\build.ps1 -TargetOS linux -TargetArch amd64
```

### Option 3: Docker / Docker Compose

```bash
# Full image (includes MinGW-w64 cross-compilers for online EXE builds, TZ=Asia/Shanghai)
docker build -f deploy/Dockerfile -t phishguard .
docker run -d -p 8080:8080 -v phishguard-data:/data phishguard

# Slim image (recommended when online EXE compilation is not needed)
docker build -f deploy/Dockerfile --target runtime-slim -t phishguard:slim .

# Hardened production compose (read-only rootfs, cap_drop ALL, resource limits, log rotation)
docker compose -f deploy/docker-compose.yml up -d
```

> **Note**: SQLite uses a single-writer model; do not horizontally scale multiple replicas (`--scale`) against the same `/data` volume.

### Option 4: Local Hot-Reload Development

```bash
# Terminal 1: Start Go backend in dev mode (without embedded frontend)
cd backend
go run ./cmd/phishguard -dev -addr 127.0.0.1:8080 -data-dir ./data

# Terminal 2: Start Vite dev server (port 5174; reads data/config.toml admin_path and proxies API)
cd frontend
npm ci
npm run dev
```

### Run Your First Drill in 5 Minutes

1. **Sign In**: Open the console URL from the startup banner and sign in with the generated admin credentials.
2. **Prepare Audience & Drill Rosters**: Go to **Preparation → Audience**, build your org tree, import people (CSV/JSON), and organize target groups into reusable **Drill Rosters**.
3. **Configure Delivery & Landing Site**:
   - In **Delivery → Mail Delivery**, configure an SMTP account or sender pool and verify connectivity + DNS (MX/SPF/DMARC/DKIM);
   - In **Preparation → Template Hub**, instantiate a built-in drill kit (or author templates & multi-page scenarios manually), bind the scenario in **Landing Sites**, and start the site.
4. **Create & Precheck Campaign**: Open **Workspace → Campaigns → New Campaign**, complete the 3-step wizard (including open-tracking pixel and server-side password redaction toggles), review the **Precheck** and 5-node topology bar, and optionally send a single preview email.
5. **Launch, Monitor & Report**: Configure immediate, scheduled, or multi-wave delivery and launch; open the **War Room** for live tracking; export native PDF/HTML/DOCX/JSON reports or cold-archive when complete.

---

## Architecture & Interaction Flow

```mermaid
flowchart LR
  subgraph Admin["Admin Console (Random Path /manage-xxxx/)"]
    UI["React 19 + Vite 8 + Tailwind 4<br/>Global AI Copilot / War Room / 6-Tab Settings"]
    MCP["Streamable HTTP MCP<br/>8 Groups / 123 Tools / ?mode=compact"]
  end

  subgraph Core["PHISHGUARD Single-Binary Go 1.25 Core"]
    API["Admin HTTP API + SSE Broker<br/>Cookie Session + CSRF + Audit"]
    Sched["Delivery Scheduler (8 Workers)<br/>SMTP Pools / Org Routes / Breaker"]
    Flow["Multi-Page Scenario & Sandbox Engine"]
    Build["MinGW-w64 Payload Builder<br/>L0 / L1 / L2 CAS + AGCF TLV"]
    Guard["AccessGuard 64-Shard Limiter<br/>Banned IPs (CIDR) + banned_emails + UA Filter"]
    Notif["Notification Center + 4-Channel Webhooks<br/>Per-Channel 6-Event Subscriptions"]
    DB[("SQLite WAL Split Pool<br/>Master-Key AES-256-GCM")]
  end

  subgraph Edge["Target Interaction Surface"]
    Site["Hosted Landing Sites (Port / Vhost / Tunnel)<br/>/o /r /qr /flow /event /assets + Callbacks"]
    Beacon["HTTPS Callback Listeners (TLS 1.2+)<br/>ECDH P-256 Envelope + 64-Frame Replay Window"]
  end

  UI & MCP --> API
  API --> DB
  Sched -->|"SMTP / Direct MX"| Edge
  Site --> Guard --> Flow --> DB
  Beacon --> Guard --> DB
  Flow & Sched --> Notif
  Build --> DB
```

### End-to-End Target Interaction Flow (Strict Cookie vs. URL Session Transport)

Email first-hop links (`click` / `qr` tokens) work with both natural entry formats (e.g., `{entry}?state={token}`, `/sso/{token}`) and classic `/r/{token}` / `/qr/{token}` in either mode. **Once exchanged for a `page` session, all in-site requests strictly follow the site's configured transport mode with zero cross-mode fallback:**

```mermaid
sequenceDiagram
    autonumber
    actor U as Target User
    participant S as Drill Plane (Landing Site / C2)
    participant F as Flow Engine & Storage (Flow / SQLite)
    participant C as Management Console (SSE / 4-Channel Webhooks)

    Note over U,C: Stage 1: Email Open, First-Hop Click, or QR Scan
    U->>S: Load open pixel · GET /o/{open_token} (per-campaign toggle, default injected before </body>)
    S->>F: SHA-256 cache/DB lookup + scanner detection, record email_opened
    F-->>C: Push live SSE open counter update
    S-->>U: 200 OK (1x1 transparent GIF, HEAD probes ignored)

    U->>S: First-hop click (natural /{entry}?state={click}, /sso/{click}, or /r/{click} / /qr/{qr})
    S->>F: IP rate limit/ban check + site ownership check + record link_clicked / qr_scanned, mint page_token
    F-->>C: Push live SSE click counter (+ real-time Webhook for channels subscribed to link_clicked)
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
    S->>F: Rate limit/ban check + 500ms dedup + current-page check (stale tab → drop_events) + optional password redaction + write form_submitted
    F-->>C: Push SSE + in-app notification & per-channel subscribed Feishu/WeCom/DingTalk/Webhook alerts
    F->>F: Evaluate boolean condition tree and advance FlowSession
    S-->>U: 200 JSON action directive (navigate / alert / feedback / landing / redirect / end_flow)

    opt Button Click or Auto-Timer Trigger
        U->>S: Cookie: GET /flow/trigger (same-origin) / URL: GET /flow/{tok}/trigger
        S->>F: Verify declared trigger & policy on current page, advance flow
        S-->>U: 200 JSON next action directive
    end

    opt Attachment Drill: Execute Per-Target EXE Payload
        U->>S: Encrypted callback · C2 dedicated self-signed TLS port (ECDH P-256 + HKDF + AES-256-GCM)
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

### 1. Org Tree, People Directory & Drill Rosters

- **Decoupled Identity & Org History**: Maintains a hierarchical org tree (`org_units`), person entities (`persons`), multiple email addresses (`person_addresses`), and time-bounded org placements (`memberships`) so transfers, dual roles, and departures never rewrite historical drill attribution.
- **Flat Drill Rosters (`rosters` / `roster_members`)**: Group employees by department import or individual search, export CSVs, and inspect linked campaigns—zero version-publishing friction.
- **Snapshot-on-Enroll Targets**: Enrolling targets into a campaign freezes each target's email, display name, and `org_path_snapshot` onto `campaign_targets` so future reorganizations never distort past metrics.

### 2. Precheck, Sender Pool Routing & At-Most-Once Delivery

- **Structured Precheck**: Validates sender channel, template, live site status, target count, schedule validity, and tracking configuration before launch, separating hard blockers from warnings.
- **Sender Pools & Strict Org-Unit Routing**: Supports single SMTP accounts or multi-account pools (`round_robin`, smooth `weighted`, priority `failover`) with per-account daily/hourly caps and minimum-interval guardrails. Org-unit routes (`sender_routes`: longest org-path prefix match) enforce **strict isolation**—if a routed account trips its circuit breaker (3 consecutive pre-DATA failures → 5m cooldown) or hits cap, those recipients remain pending instead of leaking onto another sender.
- **At-Most-Once Pipeline**: Database send leases (`claimed` / `claim_job_id`, 15-minute lease timeout reaper) ensure every target is sent at most once across immediate, scheduled, auto-chained interval, and multi-wave `batch_schedule` jobs, guarded by `schedule_version`. See [docs/scheduling.md](docs/scheduling.md).

### 3. Programmable Landing Sites, Entry Links & Strict Session Isolation

- **Dual Hosting + Tunnels**: Supports dedicated-port HTTP/HTTPS and shared domain virtual hosting (default 80/443, rebindable to non-root ports like 8080/8443 in **Settings → Network & Toolchain**, with optional ACME TLS) plus built-in Cloudflare Quick/Named Tunnels.
- **Entry Links & Session Transport**: Customizable tracking prefixes (`/o`, `/r`, `/qr`, `/flow`, `/event`, `/assets`), named entry-link formats (`{{.ClickURL:<format>}}`), and strict **URL parameter** (`?t=`) or **HttpOnly Cookie** session isolation.
- **Access Fence, Simulator & Callback Capture**: Supports CIDR allow/deny rules, offline GeoIP with custom enterprise intranet zone mapping, time windows, and side-effect-free `sites_simulate` testing; opt-in allowlisted **Callback Capture (`site_callback_captures`)** logs and auto-redacts CORS/CSRF/OAuth drill callbacks.

### 4. Multi-Page Scenario Engine, Sandbox Autoplay & Password Redaction

- **State Machine & Zero-Downtime Hot-Publish**: 6 page types (`form`, `static`, `redirect`, `delay`, `external`, `proxy`), 4 triggers (`form_submit`, `button_click`, `auto_timer`, `page_load`), and nested boolean condition trees with HTTP checks and pipelines. Live sites serve immutable published snapshots (`scenario_published_snapshots`), so draft edits never break active drills until explicitly published.
- **In-Memory Sandbox Autoplay**: Test multi-step flows with a virtual cursor directly inside the editor without binding a live site; victim-side telemetry loads an external content-addressed script (`/assets/_rt.<hash>.js`) capturing active dwell time (`dwell_ms`).
- **Tracking & Privacy Controls**: Campaign creation and edit modals group **Inject email open-tracking pixel** (default on; disable per drill for strict image-blocking gateways) alongside **Do not persist real passwords on server** (replaces password values with `[REDACTED:len=N]` before storage and alerts while preserving counts and flow evaluation).

### 5. Live SOC War Room, Multi-Format Reports & Verifiable Cold Archives

- **Live SOC War Room**: Fullscreen zero-scroll HUD driven by SSE showing delivery progress, behavior funnel, department risk rankings, geographic breakdown, and live hit feed with instant privacy masking (`P`).
- **Native Multi-Format Reports**: Generate **PDF**, **self-contained HTML**, **Word (`.docx`)**, **structured JSON**, and **SVG** reports—strictly redacting plaintext passwords and sanitizing CSV formula injection.
- **Cold Archives & Material Bundles**: Completed/cancelled campaigns archive into SHA-256 verified ZIP packages (`manifest.json` + NDJSON + CSV + PDF + evidence) and reclaim DB space with one-click restore; `.pgbundle` bundles export/import reusable templates, scenarios, attachments, and site assets while stripping all targets, credentials, and telemetry.

### 6. C++ Payload Builder, Encrypted Callbacks & Telemetry Attribution

- **Four Immutable-Versioned Resources**: `Behavior` (multi-file C++17 workspace IDE + `resources/` `RT_RCDATA` embedding + allowlisted compile flags), `Transport` (including 3 read-only built-in presets `builtin-https-raw@v1` / `json` / `form`), `Packaging` (icon/resource cloning, manifest stripping, VersionInfo, Authenticode signature, `.lnk` shortcuts, AES-256 ZIP), and `Recipe`.
- **Zero-Recompile Caching & In-Memory Config Patching**: L0 runtime base → L1 PE packaging → L2 per-target 256 KiB `AGCF` TLV patch—changing endpoints, keys, or decoy files skips C++ compilation completely.
- **End-to-End Encrypted Wire Protocol**: ECDH P-256 + HKDF-SHA256 (`pg-env-v1`) + AES-256-GCM full-header AAD (`OuterMagic=0x01`), 3 transport codecs (`raw`, `json_b64`, `form_b64`), and 64-frame sliding replay protection; Callback Manager offers both **By Host** and **By Callback Run** views with Evidence CAS quotas/GC and keyring management. See [docs/agent-builder.md](docs/agent-builder.md).

### 7. Unified Ban Lists, Per-Channel Event Webhooks & Interception Logs

- **Unified Ban Lists (Settings → Security & Filtering → Ban Lists)**:
  - **Banned IPs**: Combines automatic rate-limit blocks and manual IP/CIDR entries (1h / 24h / 7d / 30d / permanent) with clear ban reasons and one-click unban;
  - **Banned Emails (`banned_emails`)**: Combines automatic 5xx hard-bounce bans and manual exclusions with **dual enforcement**—automatically skips outbound sends AND silently drops form submissions and C2 callbacks.
- **Protection Rules (Settings → Security & Filtering → Protection Rules)**: Configures the 5 rate-limit auto-ban rules (form/C2/anonymous visits) alongside email-gateway scanner UA filters with a live sample tester.
- **Per-Channel Event Webhooks (Settings → Notifications & Webhooks)**: Supports Feishu, WeCom, DingTalk, and Generic JSON Webhooks (HTTPS-only, SSRF-guarded, HMAC-SHA256 signing) with **per-channel event subscriptions across 6 event types**:
  - Drill activity: `link_clicked` (opt-in—delivers real-time link clicks directly to subscribed webhooks without flooding the in-app notification bell, scanner-filtered and per-target deduplicated), `file_downloaded`, `credential_submitted`;
  - Drill & guard: `campaign_completed`, `campaign_auto_paused`, `form_submit_abuse`.
- **Audit & Interception Logs (System → Audit & Drops)**: Tracks all operator/MCP mutations in **Audit Logs** and reviews scanner drops, duplicate submits, blocked emails, and invalid tokens in **Interception Logs** with campaign filtering, privacy masking, and CSV export.

### 8. Global AI Copilot, Built-in MCP Server & Signed Offline Upgrades

- **Context-Aware Global AI Copilot (`Ctrl/Cmd+I`)**: Docked right-hand assistant adapting to the active page (email template / scenario page / scenario list / payload builder / global mode) with a **41-tool 3-tier fail-closed policy** in chat (24 auto read tools, 17 explicit UI-approval write tools, all sending/destructive actions permanently blocked).
- **Built-in Streamable HTTP MCP Server**: Mounted at `{adminPath}/mcp` (disabled by default), supporting read-only/read-write tokens, `?groups=...` narrowing, and `?mode=compact` discovery (**8 tool groups / 123 tools** + 4 built-in guide resources + 3 prompts) plus the [skills/phishguard-mcp-ops/](skills/phishguard-mcp-ops/SKILL.md) Agent Skill. See [docs/mcp.md](docs/mcp.md).
- **Ed25519-Signed Offline Upgrades (`.pgupdate`)**: Build and sign update packages with `cmd/packupdate`; **Settings → System Update** verifies signatures, probes the new binary, creates automatic pre-update SQLite backups (retains 5 in `data/backups/`), and atomically swaps & restarts.

---

## Security Baseline

- **Isolated Admin Surface & Auth**: Random admin path (`/manage-<hex>/`), HttpOnly + SameSite=Strict cookies, Double-Submit CSRF protection, 12–1024 character passwords (PBKDF2-SHA256, 210,000 iterations), and login brute-force throttling.
- **At-Rest Encryption & Key Rotation**: SMTP passwords, DKIM private keys, LLM API keys, webhook secrets, and Cloudflare tunnel tokens are encrypted with AES-256-GCM using a 32-byte master key (`data/master.key`) with context-bound AAD; rotate offline anytime via `phishguard rotate-master-key`.
- **Outbound SSRF Defense**: Webhooks, site proxies, URL probes, and GeoIP downloads run through `safeweb` blocking loopback, RFC1918 private, link-local, and cloud metadata endpoints (LLM endpoints and connectivity probes expose explicit private-network toggles in Settings).
- **Compliance by Default**: Mandatory authorized-use acknowledgment at login, complete audit trails for console and MCP mutations, and conservative data retention (`auto_cleanup: false` by default). See [SECURITY.md](SECURITY.md).

---

## CLI Flags, Reverse Proxy & Maintenance

### Main Binary (`phishguard`)

```bash
phishguard [flags]
phishguard version
phishguard rotate-master-key [-data-dir data] [-db-path ""]
```

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-addr` | `0.0.0.0:8080` | Admin console listen address (bind `127.0.0.1:8080` behind a TLS reverse proxy in production) |
| `-data-dir` | `data` | Runtime data directory (`config.toml`, `master.key`, `phishguard.db`, `attachments/`, `evidence/`, `archives/`, `backups/`, `updates/`) |
| `-db-path` | `<data-dir>/phishguard.db` | Custom SQLite database path |
| `-trusted-proxies` | `""` | Comma-separated trusted proxy IPs/CIDRs for `X-Forwarded-For` / `X-Real-IP` |
| `-tls-cert` / `-tls-key` | `""` | Native HTTPS PEM cert and key for the admin listener (must be paired) |
| `-log-level` | `info` | Log level: `debug` / `info` / `warn` / `error` |
| `-dev` | `false` | Development mode (disables embedded frontend serving) |
| `-healthcheck` | `false` | Probes local `/healthz` and exits `0`/`1` (used by container healthchecks) |
| `-version` | `false` | Prints version, commit, and runtime details then exits |

### Key Environment Variables & `config.toml`

- **`data/config.toml`**: `admin_path`, `timezone` (default `Asia/Shanghai`), `guard_max_buckets` (default `4096`).
- **Environment variables**:
  - `GOMEMLIMIT` / `PHISHGUARD_MEM_LIMIT`: Go soft memory limit (default `512MiB`, accepts e.g. `1GiB` or `off`);
  - `PHISHGUARD_MINGW_X64` / `PHISHGUARD_MINGW_X86`: Override MinGW-w64 cross-compiler paths;
  - `PHISHGUARD_UPDATE_PUBKEY` / `PHISHGUARD_DISABLE_SELF_UPDATE` / `PHISHGUARD_EXTERNAL_SUPERVISOR`: Control `.pgupdate` public key trust, disable self-update, or delegate restart to an external supervisor;
  - `PHISHGUARD_REPORT_FONT`: Custom font file path for PDF report generation.

### Backups, Restore & Offline Password Reset

- Use **Settings → Operations & Health** for consistent online SQLite backups (`VACUUM INTO`), incremental vacuum, and retention policy controls.
- Reset a forgotten admin password offline with `python3 deploy/scripts/change-admin-password.py --data-dir ./data --confirm-stopped`.
- See [docs/backup-restore.md](docs/backup-restore.md) for the complete operations runbook.

---

## Tech Stack, Project Layout & Testing

### Stack

- **Backend**: Go `1.25.0` (pure Go `CGO_ENABLED=0`), `modernc.org/sqlite` (WAL split pool), embedded precompressed assets (Brotli + Gzip), SSE broker, Streamable HTTP MCP
- **Frontend**: React `19.2`, TypeScript `6.0`, Vite `8.0`, Tailwind CSS `4.3`, TanStack Query `5`, React Router `7`, React Flow `12`, Radix UI, CodeMirror `6`, Vitest `4`

### Repository Layout

```text
.
├── backend/
│   ├── cmd/
│   │   ├── phishguard/       # Server entrypoint, startup banner, rotate-master-key subcommand
│   │   ├── packupdate/       # Ed25519 .pgupdate packager & verifier
│   │   └── genapitypes/      # Go DTO → TypeScript generator
│   ├── internal/             # API routes/handlers, domain models, SQLite store, scheduler, flow engine, builder, telemetry, MCP, guard, GeoIP, updater
│   └── pkg/                  # Error envelopes, contract keys, i18n translations, proxytrust, safeweb, validator
├── frontend/
│   ├── src/
│   │   ├── api/              # Endpoint registry, generated.ts types, query keys & clients
│   │   ├── design-system/    # Primitives, accent themes, Modal/Sheet shells
│   │   ├── i18n/             # 9 lazy-loaded route namespaces (zh-CN / en-US)
│   │   └── modules/          # Dashboard, Campaigns, Kits, Audience, Templates, Scenarios, Attachments, Sites, SMTP, Beacon, Builder, Global AI, Audit, Notifications, Settings, War Room
│   └── scripts/              # Version sync & unused-export checker
├── deploy/                   # Multi-stage Dockerfile (full/slim), docker-compose.yml & build/test/release/password scripts
├── docs/                     # Complete technical docs, external LLM entry point & screenshots
└── skills/                   # phishguard-mcp-ops Agent Skill for AI clients
```

### Tests & Quality Gates

```bash
# Backend vet + full test suite (routes contract, TS type freshness, AST dead-export check, SQLite tests)
cd backend && go vet ./... && go test ./...

# Regenerate frontend TypeScript API types
cd backend && go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts

# Frontend typecheck, ESLint, zero dead-exports check & Vitest suite
cd frontend && npm run typecheck && npm run lint && npm run check:dead-exports && npm test

# Or run the bundled scripts
bash deploy/scripts/test.sh
bash deploy/scripts/test-frontend.sh
```

---

## Documentation Index

| Document | Description |
| :--- | :--- |
| [docs/README.md](docs/README.md) | Documentation hub and reading order for external AI models |
| [docs/agent-setup.md](docs/agent-setup.md) | Executable 7-step MCP playbook from blank instance to launch-ready drill |
| [docs/mcp.md](docs/mcp.md) | Built-in MCP server reference (8 groups / 123 tools, compact mode, Copilot policy, troubleshooting) |
| [docs/agent-builder.md](docs/agent-builder.md) | C++17 payload workspaces, L0/L1/L2 caching, ECDH P-256 wire protocol & telemetry attribution |
| [docs/scheduling.md](docs/scheduling.md) | Delivery scheduler, sender pools, strict org-unit routes, waves, pause/resume & crash recovery |
| [docs/api-contract.md](docs/api-contract.md) | HTTP Admin API conventions, optimistic locking, idempotency, RFC 9457 errors & type generation |
| [docs/backup-restore.md](docs/backup-restore.md) | `data/` inventory, backups, `.pgupdate` upgrades, master-key rotation, cold archives & password reset |
| [docs/architecture-i18n-and-time.md](docs/architecture-i18n-and-time.md) | Bilingual error contracts, UTC ms & UTC+8 time semantics, SQLite baseline & frontend conventions |
| [skills/README.md](skills/README.md) | Agent Skill installation for Antigravity, Claude Code, Codex & Cursor |
| [SECURITY.md](SECURITY.md) | Authorized-use boundaries, private vulnerability reporting & hardening baseline |
| [CHANGELOG.md](CHANGELOG.md) | Release history |

---

## Compliance & Disclaimer

PHISHGUARD is an open-source dual-use enterprise security assessment and awareness platform. By downloading, deploying, or operating this software, you confirm that:

1. You have obtained **explicit written authorization** covering the target organization, recipient scope, testing window, and drill design;
2. You will not use this software for unauthorized phishing, social engineering, malware distribution, or data theft;
3. This software is provided **"AS IS"**, without warranty of any kind; the authors and contributors assume no liability for misuse, policy violations, or direct/indirect damages.

---

## License

Licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE).

# PHISHGUARD (fishtool)

**Self-hosted Enterprise Phishing Drill & Security Awareness Platform**

`v2.16.0` · Go 1.25 · React 19 · Single Binary · SQLite · Zero External Runtime Dependencies

[简体中文](README.md) | **English**

> ⚠️ **AUTHORIZED USE ONLY**
> This project is strictly intended for **explicitly authorized** enterprise security awareness training, internal phishing drills, and authorized red-team assessments. Unauthorized attacks or credential harvesting are strictly prohibited. Users assume full legal and compliance responsibility.

---

## Table of Contents

- [What It Solves](#what-it-solves)
- [Screenshots](#screenshots)
- [Deployment and Quick Start](#deployment-and-quick-start)
- [MCP and Agent Skill: AI-Assisted Operations](#mcp-and-agent-skill-ai-assisted-operations)
- [Architecture and Dual-Plane Isolation](#architecture-and-dual-plane-isolation)
  - [End-to-End Target Interaction Flow](#end-to-end-target-interaction-flow)
- [Core Drill Engineering Designs](#core-drill-engineering-designs)
  - [1. Organizations, People, and Rosters: Decoupled Identity and Snapshot Freezing](#1-organizations-people-and-rosters-decoupled-identity-and-snapshot-freezing)
  - [2. Lifecycle and Precheck: Separating Schedule Persistence from Arming](#2-lifecycle-and-precheck-separating-schedule-persistence-from-arming)
  - [3. Delivery Engine: At-Most-Once Semantics, 4-Stage Pipeline, and Fail-Safe Pause](#3-delivery-engine-at-most-once-semantics-4-stage-pipeline-and-fail-safe-pause)
  - [4. Batch Scheduling, Wave Inspection, and SMTP Pool Routing](#4-batch-scheduling-wave-inspection-and-smtp-pool-routing)
  - [5. Tracking Attribution, Multi-Channel Distribution, and Anti-Scanner Noise Reduction](#5-tracking-attribution-multi-channel-distribution-and-anti-scanner-noise-reduction)
  - [6. Multi-Page Interactive Scenario Engine, Sandbox Dry-Run, and Custom Form Capture](#6-multi-page-interactive-scenario-engine-sandbox-dry-run-and-custom-form-capture)
  - [7. Two-Stage EXE Payload Builds and Beacon Callback Attribution](#7-two-stage-exe-payload-builds-and-beacon-callback-attribution)
  - [8. Review Analytics, Tri-Format Reports, and Verifiable Cold Archives](#8-review-analytics-tri-format-reports-and-verifiable-cold-archives)
  - [9. Live SOC War Room: Single-Viewport Command Cockpit and Signal-Pure Aggregation](#9-live-soc-war-room-single-viewport-command-cockpit-and-signal-pure-aggregation)
- [Performance Architecture and Memory Governance](#performance-architecture-and-memory-governance)
- [Security Baseline and Engineering Trade-offs](#security-baseline-and-engineering-trade-offs)
- [CLI Flags, Reverse Proxy, and Maintenance](#cli-flags-reverse-proxy-and-maintenance)
- [Tech Stack, Directory Layout, and Testing](#tech-stack-directory-layout-and-testing)
- [Documentation Index](#documentation-index)
- [Compliance and Disclaimer](#compliance-and-disclaimer)
- [License](#license)

---

## What It Solves

Running a serious enterprise phishing drill is far more complex than blasting a link to a mailing list. Operators immediately run into hard engineering problems in real-world environments:

- **Duplicate email incidents**: Process restarts, transient network errors, or concurrent schedulers sending the same phishing email twice to the same employee immediately blow the drill's cover.
- **Organizational churn corrupting historical reports**: When employees leave, transfer departments, or change email addresses, looking back at last quarter's drill report breaks departmental breakdowns.
- **False clicks from security gateways**: Secure email gateways and IM link-preview bots prefetch links ahead of real users, inflating open and click rates with synthetic noise.
- **Overly simplistic single-page lures**: Modern corporate authentication involves login + MFA / SMS verification / secondary confirmation; a static single-page clone cannot model realistic user flows.
- **Operational scale and audit requirements**: After a drill concludes, security teams must deliver redacted executive reports, archive verifiable cold backups for compliance, and finely pace waves across departments.

**PHISHGUARD (fishtool)** packages the complete drill lifecycle—**Audience Governance → Templates & Multi-Page Scenarios → Prechecks & Batched Delivery → Landing Site Hosting & Anti-Noise Attribution → EXE/Beacon Integration → Live SOC War Room, Analytics, Multi-Format Reports & Cold Archiving**—into a single zero-dependency binary (frontend embedded via `go:embed`, backed by pure-Go SQLite).

---

## Screenshots

> Captured from a local `v2.16.0` demo instance running the embedded console (`frontend`) at `1440×900` desktop / `1920×1080` War Room, featuring light/dark modes, Cobalt Blue / Classic Indigo accent themes, three font-scale presets, and Chinese/English UI switching.

**Live SOC War Room (1920×1080 single-viewport command cockpit · 120fps GPU compositing · SSE live push · hotkeys `F` fullscreen / `P` privacy mask / `M` audio / `Space` motion / `R` refresh)**

![Live SOC War Room](docs/screenshots/14-war-room.png)

| Console Dashboard | Campaign Detail (7 Task Tabs + Conversion Funnel) |
|---|---|
| ![Dashboard](docs/screenshots/02-dashboard.png) | ![Campaign Detail](docs/screenshots/04-campaign-detail.png) |

| Multi-Page Scenario Editor & Snapshot Hot-Publish | Landing Site Hosting & Tunnels |
|---|---|
| ![Scenario Editor](docs/screenshots/07-scenario-editor.png) | ![Landing Sites](docs/screenshots/08-sites.png) |

| Dynamic Tracking Attachments (PDF / DOCX / ICS) | Allowlisted Site Callback Capture (CORS / CSRF / OAuth) |
|---|---|
| ![Dynamic Tracking Attachments](docs/screenshots/09-attachments.png) | ![Site Callback Capture](docs/screenshots/10-site-callbacks.png) |

| Campaign Management | Distribution Links & QR Channels |
|---|---|
| ![Campaigns](docs/screenshots/03-campaigns.png) | ![Distribution Links](docs/screenshots/13-distribution-links.png) |

| Organization Tree & Audience Governance | System Settings (Grouped Navigation & Runtime Overview) |
|---|---|
| ![Organization Tree](docs/screenshots/05-organization.png) | ![System Settings](docs/screenshots/12-settings.png) |

---

## Deployment and Quick Start

### Option 1: Single-Binary Production Build (Recommended)

Pure Go (no CGO required) with out-of-the-box cross-compilation for `linux/amd64`, `linux/arm64`, `linux/loong64`, and `windows/amd64`:

```bash
# Linux / macOS (embeds frontend automatically; outputs to dist/)
bash deploy/scripts/build.sh
bash deploy/scripts/build.sh --goos linux --goarch amd64 -o dist/fishtool-linux

# Windows PowerShell
.\deploy\scripts\build.ps1
.\deploy\scripts\build.ps1 -TargetOS linux -TargetArch amd64
```

### Option 2: Docker / Docker Compose

```bash
# Build and run (embeds frontend, includes MinGW for online EXE builds, default TZ=Asia/Shanghai)
docker build -f deploy/Dockerfile -t fishtool .
docker run -d -p 8080:8080 -v fishtool-data:/data fishtool

# Production recommended: read-only rootfs + dropped capabilities + resource limits
docker compose -f deploy/docker-compose.yml up -d --build
```

> If online EXE compilation is not needed, build with `--target runtime-slim` for a smaller container image.

### Option 3: Local Source Development

```bash
# 1. Start the backend (initializes the DB on first run and prints the random admin path + initial credentials once)
cd backend && go run ./cmd/fishtool

# 2. Start the frontend console (Vite :5174 automatically proxies /api to :8080)
cd frontend && npm install && npm run dev
```

### Run Your First Drill in 10 Minutes

| Step | Web Console Action | Equivalent MCP Tools |
| :---: | :--- | :--- |
| 0 | Sign in to `http://<host>:8080/manage-xxx/` using the startup banner credentials | Enable MCP and issue a Bearer token |
| 1 | Audience → Build org tree → Import people via CSV and publish a roster version | `org_units_create` / `persons_import` / `roster_version_publish` |
| 2 | SMTP → Create an SMTP account or sending pool → Run non-intrusive handshake check | `smtp_accounts_create` / `smtp_accounts_test` · `smtp_pools_test` (`validate_only: true`) |
| 3 | Email Templates → Author a template containing `{{.TrackingBaseURL}}/r/{{.ClickToken}}` | `templates_create` |
| 4 | Scenarios → Drag-and-drop multi-page flow → Sandbox dry-run → Validate graph | `scenarios_create` / `scenario_pages_create` / `scenarios_validate` |
| 5 | Landing Sites → Bind scenario, set reachable `public_url` → Start site | `sites_create` / `sites_start` |
| 6 | Campaigns → Create campaign, bind roster & schedule → Pass all prechecks → Start delivery | `campaigns_create` / `campaigns_precheck` / `campaigns_start` |
| 7 | Campaign Detail → Inspect wave recipients, funnel, and forms → Preview & export PDF / HTML / Word reports | `campaign_summary` / `campaign_debrief` / `campaigns_report_json` |

---

## MCP and Agent Skill: AI-Assisted Operations

PHISHGUARD ships with a built-in **MCP (Model Context Protocol) server** over Streamable HTTP + JSON-RPC 2.0 (supporting protocol revisions `2025-06-18` / `2025-03-26` / `2024-11-05`, `19 tool groups / 245 tools`, plus built-in Resources & Prompts). The console recommends **`?mode=compact` discovery mode** by default (exposing up to 6 high-signal entrypoints—`mcp_search_tools`, `mcp_invoke_tool`, `drill_overview`, `campaign_summary`, `campaign_debrief`, and `audience_prepare_roster`—with bilingual EN/ZH ranked search and smart schema elision, saving ~97% context tokens) alongside **`?groups=...` client group narrowing**. Paired with the bundled **Agent Skill**, external AI clients can safely prepare drills, compose multi-page scenarios, run prechecks, and generate auto-masked post-drill debriefs, backed by per-tool, per-group, and per-token MCP invocation statistics in the console.

### Security Controls

- **Disabled by default & group-scoped exposure**: Enable the endpoint under **Settings → MCP**, selectively check which tool groups to expose, and issue Bearer tokens; unchecked groups are excluded from `tools/list`, and client `?groups=` filters can only narrow—never expand—exposure.
- **Read-only tokens & separate sending master switch**: Issue strict read-only tokens when needed (mutating tools are hidden from `tools/list`). The global **Allow AI Sending (`allow_sending`)** switch is **off by default**—while off, AI clients can only create drafts, save schedules, run prechecks, and execute `smtp_accounts_test` / `smtp_pools_test` with `validate_only: true`; all live send and campaign-arming operations are rejected server-side.
- **Anti-accidental deletion, idempotency & Origin verification**: Destructive tools (delete / archive / revoke) require an explicit `confirm: true`; all mutating calls support `command_id` idempotency keys; requests carrying an `Origin` header enforce same-host verification against DNS rebinding; binary in-context replies are capped at `256 KiB`; `settings_mcp`, `settings_llm_get`, and `settings_connectivity_get` are strictly read-only over MCP (host security boundaries, ACME, trusted proxies, vhost listener ports, and compiler paths are console-only) to prevent self-escalation or loosening private-network policies.
- **Token-level audit attribution**: Every MCP invocation is recorded in the audit log as `admin via mcp:<token-name>`.

### Client Configuration Example

```jsonc
{
  "mcpServers": {
    "fishtool": {
      "type": "http",
      "url": "http://127.0.0.1:8080/manage-xxxx/mcp?mode=compact",
      "headers": { "Authorization": "Bearer <plaintext-token-shown-on-creation>" }
    }
  }
}
```

### Companion AI Operations Resources

- **Ready-to-use Agent Skill**: [skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) (7-step drill SOP, template variable allowlist, multi-page flow contract, landing site `bind_addr`/`public_url` decision matrix; see [skills/README.md](skills/README.md) for installation)
- **Zero-to-ready AI setup playbook**: [docs/agent-setup.md](docs/agent-setup.md)
- **MCP protocol & full tool reference**: [docs/mcp.md](docs/mcp.md)

---

## Architecture and Dual-Plane Isolation

PHISHGUARD strictly separates the **Management Plane** from the **Drill (Target) Plane** at runtime. Each plane runs on an independent HTTP router and network listener, structurally preventing any target-side request from reaching management endpoints:

```text
┌─────────────────────────────────────────────────────────────────────────────┐
│ Management Plane (random path /manage-<random>, dedicated listener, TLS)    │
│  ├── Web Console (React 19 / SOC War Room, live SSE, EN/ZH & Light/Dark)    │
│  ├── Admin REST API + field-level Before→After audit + 4-channel alerts     │
│  └── Built-in MCP Server (/manage-<random>/mcp, 19 groups / 245 tools)      │
└──────────────────────────────────┬──────────────────────────────────────────┘
                                   │ SQLite (WAL writer + reader pool + migrations v1–v11 + master key + stamp)
┌──────────────────────────────────▼──────────────────────────────────────────┐
│ Drill Engine (serial per-campaign scheduler + pipeline + sandbox + reports) │
│  ├── Scheduler (1 serial worker per campaign, global cap 8, versioned)      │
│  ├── Delivery Pipeline (Load → Personalize → Build EXE → Deliver)           │
│  └── SMTP Pool Routing (org routing / circuit breaker / UTC+8 daily cap)    │
└──────────────────────────────────┬──────────────────────────────────────────┘
                                   │ Port HTTP/HTTPS · configurable vhost ports · Quick/Named Tunnel · C2 TLS
┌──────────────────────────────────▼──────────────────────────────────────────┐
│ Drill Plane (isolated from Management Plane; zero-downtime live hot reload) │
│  ├── Custom Route Prefixes (defaults: /o · /r · /qr · /flow · /event · /assets)│
│  ├── Policy & Decoy: CIDR / GeoIP / Time-Window fence · headers · mounts    │
│  ├── Anti-Noise Guard: gateway/scanner/bot tagging · fallback · drop_events │
│  └── Beacon Listeners: multi-port self-signed TLS + RSA/AES-GCM frames      │
└─────────────────────────────────────────────────────────────────────────────┘
```

### End-to-End Target Interaction Flow

The diagram and table below trace a target's complete journey from opening an email to completing a multi-page flow or running an EXE payload, showing every endpoint triggered and the platform's internal checks, state transitions, persistence, and alerting:

```mermaid
sequenceDiagram
    autonumber
    actor U as Target User
    participant S as Drill Plane (Landing Site / C2)
    participant F as Flow Engine & Storage (Flow / SQLite)
    participant C as Management Console (SSE / 4-Channel Alerts)

    Note over U,C: Stage 1: Email Open, Link Click, or QR Scan
    U->>S: Load hidden pixel · GET /o/{open_token}
    S->>F: SHA-256 cache/DB token lookup + scanner UA tagging, write email_opened
    F-->>C: Push live SSE open count update
    S-->>U: 200 OK (1x1 transparent GIF; HEAD probes ignored)

    U->>S: Click link GET /r/{click_token} or scan GET /qr/{qr_token}
    S->>F: IP rate limit + site ownership check (404 if invalid) + write link_clicked / qr_scanned
    F-->>S: Mint or reuse session-scoped page_token (isolated from raw click token)
    S-->>U: 302 Found → /{entry_path}?t={page_token}

    Note over U,C: Stage 2: Landing Page Render & Micro-Interactions
    U->>S: Visit page · GET /{page_path}?t={page_token}
    S->>F: Verify page_token & access_policy, create/resume FlowSession, write page_visited
    F-->>S: Render HTML-escaped target/flow variables + inject tracking & submit scripts
    S-->>U: 200 OK (simulated page; redirects to completion_path if flow finished)

    U->>S: Focus/input/10s heartbeat/leave · POST /event/{page_token}
    S->>F: IP & heartbeat rate limit + allowlisted event check, write campaign_events
    S-->>U: 204 No Content (uniform silent response; zero token oracle)

    Note over U,C: Stage 3: Form Submission, Conditional Branching & Live Alerts
    U->>S: Submit form · POST /flow/{page_token}/submit (page_id + fields)
    S->>F: Rate limit + 500ms dedup + current-page check (stale tab -> drop_events) + write form_submitted
    F-->>C: Push SSE + in-app notification & Feishu/WeCom/DingTalk/Webhook alerts
    F->>F: Evaluate boolean condition tree and advance FlowSession state
    S-->>U: 200 JSON action (navigate next page / alert retry / landing education / redirect)

    opt Button Navigation or Auto-Timer Trigger
        U->>S: GET /flow/{page_token}/trigger?type=button_click|auto_timer
        S->>F: Verify session & trigger rules, advance state machine and record event
        S-->>U: 200 JSON next action directive
    end

    opt Attachment Drill: Execute Per-Target EXE Payload
        U->>S: Encrypted callback · C2 dedicated self-signed TLS port (RSA + AES-GCM frames)
        S->>F: session/seq anti-replay + persist host info & screenshots, attribute to (campaign, target)
        F-->>C: Live host inventory and screenshot evidence in console
    end
```

| User Action | Triggered Endpoint | Platform Processing & Safeguards | Response |
| :--- | :--- | :--- | :--- |
| **Open email** | `GET /o/{open_token}` | Hash-indexed cache/DB token validation; scanner UA tagging; records `email_opened`; `HEAD` probes return directly without recording | `200` + 1×1 transparent GIF (`no-store`) |
| **Click link / Scan QR** | `GET /r/{click_token}`<br>`GET /qr/{qr_token}` | IP rate limit; invalid or cross-site tokens return `404` (never leaking routes); `HEAD` prefetch does not consume tokens; records `link_clicked` (with label) / `qr_scanned`; mints or reuses `page_token` | `302 Found` → `/{entry_path}?t={page_token}` |
| **View landing page** | `GET /{page_path}?t={page_token}` | Enforces `access_policy` (`visited_or_current` / `current_only` / `open`) and completed-flow redirect; forces HTML escaping on variables; injects runtime tracking & form-intercept script; records `page_visited` | `200` simulated HTML or `302` redirect |
| **Page interaction / Heartbeat** | `POST /event/{page_token}` | Dedicated IP & heartbeat rate limits (never starving form submits); 16 KiB payload cap + allowlisted event validation; writes `campaign_events` | Uniform `204 No Content` (zero info leak) |
| **Submit form** | `POST /flow/{page_token}/submit` | Rate limiting + 500ms replay dedup + `page_id == CurrentPageID` check (stale tabs rejected and logged to `drop_events`); disconnect-safe persistence; fires 4-channel alerts & SSE; evaluates conditional branches | `200 JSON` action (`navigate` / `alert` / `landing` / `end_flow` / `redirect` / `webhook`) |
| **Button click / Auto timer** | `GET /flow/{page_token}/trigger` | Validates session token and current-page trigger (`button_click` / `auto_timer`); advances flow state machine | `200 JSON` next action directive |
| **Run EXE payload** | C2 listener port (TLS) | RSA session-key unwrap + AES-GCM decryption + `session/seq` anti-replay; allowlisted evidence file extensions; attributes via build audit to `(campaign, target)` | Encrypted ACK frame; live host & screenshot capture |

---

## Core Drill Engineering Designs

The following nine core designs govern accuracy, safety, and controllability during enterprise drills.

### 1. Organizations, People, and Rosters: Decoupled Identity and Snapshot Freezing

Reliable drill evaluation requires clean separation of **people, email addresses, departments, and roster versions**, ensuring historical facts are never distorted by future HR changes:

- **Organization tree (`org_units`)**: Supports arbitrary nesting (`Company → Multi-level Departments`) with subtree move/rename; blocks deletion whenever child units or active memberships exist to prevent orphan data.
- **Decoupled people and addresses (`persons` + `person_addresses`)**: One person can hold multiple addresses (work/personal/other), each globally unique. When an employee changes email addresses, there is no need to recreate the person—cross-drill risk history remains continuous.
- **Time-bounded memberships (`org_unit_memberships`)**: Departmental affiliation is modeled as timestamped intervals `[valid_from, valid_to)` rather than a single mutable column, accurately answering which department an employee belonged to during a drill three months ago.
- **Versioned rosters (`rosters` → `roster_versions`)**: Rosters publish immutable versions (v1, v2, …) with added/removed diffs across versions; campaigns bind to a specific version for exact provenance in reports.
- **Snapshot-on-enroll targets (`campaign_targets`)**: Whether imported from an org subtree, roster version, tag, or raw email list, target name, email, and org path are frozen at enrollment time so subsequent renames or transfers never rewrite historical statistics.
- **Longitudinal person risk profiles**: Aggregates opens, clicks, form submissions, and beacon callbacks across all active drills to compute individual risk tiers; supports bilingual Chinese/English CSV bulk import (auto-creating missing `org_path` nodes and optionally publishing a roster version).

---

### 2. Lifecycle and Precheck: Separating Schedule Persistence from Arming

```text
                start (precheck passed)
   ┌─────────┐ ───────────────────────► ┌───────────┐  due time   ┌─────────┐
   │  draft  │                          │ scheduled │ ──────────► │ running │
   │         │ ─── immediate send ────► └───────────┘             │         │
   └─────────┘                                                    └────┬────┘
        │                                                          ▲   │ manual pause / fault circuit-break /
        │ save scheduled_at / batch_schedule                       │   │ restart / batches exhausted with remaining
        ▼                                                   resume │   ▼
   stays draft (never implicitly armed)                           ┌─────────┐
                                                                  │ paused  │
                                                                  └────┬────┘
                                                                       │ irreversible terminal states
                                                           ┌───────────┴───────────┐
                                                           ▼                       ▼
                                                     ┌───────────┐           ┌───────────┐
                                                     │ completed │           │ cancelled │
                                                     └───────────┘           └───────────┘
```

- **Saving a schedule ≠ arming a campaign**: Configuring or editing `scheduled_at` or `batch_schedule` while in `draft` only persists the plan—it never enqueues send jobs automatically. A campaign arms only when explicitly started (`POST /api/campaigns/{id}/start`) after passing prechecks.
- **Structured preflight checks (`precheck`)**: Server-side validation splits findings into **blockers (`blocking: true`)** and **non-blocking warnings (`warning`)**, each tagged with an `owner` pointing to the relevant screen:
  - **Blockers**: Valid campaign state, per-member SMTP account & TLS completeness (including every pool member), email template existence, running landing site with valid `public_url`, scenario graph validation (no broken edges or missing entry page), pending target count, and batch schedule / duplicate target checks.
  - **Warnings**: Reachability warnings when `public_url` uses private/loopback/link-local addresses for tracking links or `{{.QRCode}}`, QR payload capacity check (`len(public_url) + 4 + 32 ≤ 213` bytes), and direct-MX sender domain / recipient self-hosting conflict alerts.

---

### 3. Delivery Engine: At-Most-Once Semantics, 4-Stage Pipeline, and Fail-Safe Pause

In phishing drills, **delivery semantics are deliberately `at-most-once`, never `at-least-once`**: it is far safer to leave one target pending for operator review than to send duplicate phishing emails to the same employee.

**Per-Target 4-Stage Pipeline**:

```text
[1. Load]        Batch-level preload & cache: SMTP accounts (decrypted once), template, static attachments, site URL
      │
[2. Personalize] Mint unique tokens per target (open / click / multi-label click / qr);
      │          context-aware rendering in 3 variants (HTML-escaped / header CRLF-stripped / raw plaintext);
      │          auto-inject open pixel and inline QR CID
      │
[3. Build]       Compile per-target EXE payload when the template binds a C++ payload template
      │
[4. Deliver]     Pre-send target re-check (not removed) → SMTP delivery → write final status & delivery log
```

**Anti-Duplicate & Self-Healing Safeguards**:

- **Two-level atomic claiming + durable lock**: Only unlocked `pending` targets are eligible; jobs claim via CAS and hold durable per-target locks that are never released after a successful send. Targets removed mid-flight are caught by the pre-send re-check.
- **Pre-wire vs. post-wire failure distinction**: Automatic retry (once with backoff) occurs **only** for `PreDataError` failures before message bytes hit the network (dial, TLS handshake, AUTH, envelope). Once `DATA` enters the wire (e.g., post-`DATA` timeout or DB error), **the engine never auto-retries**.
- **Fail-safe pause instead of unattended blasting**: On crash, process restart, exhausted batches with remaining targets, or emptied queue after failures, campaigns automatically transition to `paused` and alert operators. Claimed-but-unknown targets are reconciled to `failed` on startup, and explicit **Retry Failed** (transactional status reset + re-enqueue) is the sole re-entry path.
- **Honest delivery receipt semantics**: Successful send logs explicitly read **SMTP Accepted**—reflecting upstream SMTP acceptance without misleadingly claiming guaranteed inbox placement.

---

### 4. Batch Scheduling, Wave Inspection, and SMTP Pool Routing

Large-scale drills require realistic pacing for sender reputation, SMTP quotas, and mid-campaign abort windows (full specification in [docs/scheduling.md](docs/scheduling.md)):

- **Three scheduling modes**:
  1. **Immediate**: Auto-chains waves using `send_batch_size` + `send_interval_seconds`.
  2. **Scheduled start (`scheduled_at`)**: Triggers wave 1 at the target timestamp, then auto-chains subsequent waves.
  3. **Manual batch schedule (`batch_schedule`)**: Explicit per-wave timestamps supporting both **curated waves** (explicit `target_ids`, validated so no target appears in two waves) and **pool waves** (`batch_size`, claiming the earliest N pending targets by enrollment order).
- **Three decoupled pacing layers**: Wave schedule controls *who goes when*; batch interval controls *gaps between auto-chained waves*; per-email interval (with random upper bound) staggers *individual emails inside a wave*. Each campaign runs on its own serial worker (global concurrency cap: 8), keeping concurrent campaigns non-blocking.
- **Versioned reschedule isolation**: Updating schedules on armed/running campaigns cancels pending jobs, rebuilds waves, and increments the schedule version so recovery reconciliation never lets older waves suppress newer ones.
- **Wave recipient inspector**: Clicking any wave in **Campaign Detail → Logs → Schedule Queue** (or calling MCP `campaigns_job_targets`) shows context-aware membership:
  - Curated wave → explicit target list (`curated`);
  - Pending pool wave → live FIFO preview of the next eligible targets (`pool_preview`);
  - Running/finished wave → actual per-email delivery receipts and failure reasons (`executed_logs`).
- **SMTP Pool routing & relay optimization**:
  - Per-email account selection follows: **`Org-unit sender routing → Account health (consecutive-failure circuit breaker / UTC+8 midnight daily_cap / per-account rate limit) → Pool strategy (round-robin / failover / weighted random)`**. Fallback away from a routed org sender is explicitly annotated in send logs.
  - Relay mode reuses SMTP/TLS connections within a batch per account (rotating every 50 messages or 30 seconds); Direct-MX mode resolves recipient MX records directly over port 25.
  - Includes `validate_only` handshake probes (disconnecting right after EHLO/STARTTLS/AUTH without sending mail), DNS deliverability checks (SPF / DKIM / DMARC / MX), and hard-bounce suppression lists.

---

### 5. Tracking Attribution, Multi-Channel Distribution, and Anti-Scanner Noise Reduction

- **Unified multi-channel attribution**:

| Channel | Path / Carrier | Event Recorded | Key Details |
| :--- | :--- | :--- | :--- |
| **Open pixel** | `/o/<token>` (1×1 transparent GIF) | `email_opened` | Automatically injected per campaign toggle; no manual template markup needed |
| **Link click** | `/r/<token>` | `link_clicked` | Supports default click token plus `link_labels` for independent multi-CTA tracking |
| **Inline QR code** | `/qr/<token>` (`{{.QRCode}}` / `{{.QRCodeURL}}`) | `qr_scanned` | Dynamically rendered PNG inline CID; attributed separately from link clicks |
| **Multi-page & forms** | `/flow/<token>/*` · `/event/<token>` | `page_visited` / `form_submitted` / `page_left` | Bound to flow state machine and 8 configurable behavior categories (`focus`/`blur`/`input`/`heartbeat`/`page_leave`/`link_click`/`download`/`button_click`) |
| **In-page links & downloads** | `/event/<token>` · `/assets/<name>?t=...&dl=1` | `page_link_clicked` / `file_downloaded` | 3-layer configurable tracking (blacklist/whitelist, per-element/CSS/URL rules, conversion goals); internal `?t=` propagation without leaking tokens to external URLs; authoritative server download attribution + alerts |
| **Dynamic tracking docs** | Per-target generated PDF / `.docx` / `.ics` calendar invites | `link_clicked` / `qr_scanned` | Dynamically renders personalized CTA links, hyperlinks, and vector QR codes per recipient with live sample preview |
| **Allowlisted site callbacks** | Explicit allowlist paths (e.g. `/cb/oauth`, `/cb/cors-*`) | `site_callback_captures` evidence table | Built for authorized CORS / CSRF / unvalidated `redirect_url` callback drills with body caps, auto-redaction, `?t=` target attribution, and unattributed capture |
| **Non-email distribution** | Unique tracking URL + QR code | Shares the same attribution chain | Built for WeCom / DingTalk / Feishu / SMS drills with bulk generate, revoke, and export |
| **Per-target EXE / Beacon** | Per-target download or bulk ZIP + C2 callback | Build audit + host info & screenshots | Precisely attributed to `(campaign, target)` via compile audit records |

- **Programmable landing sites & zero-downtime hot reload**: Supports both dedicated-port **HTTP/HTTPS** and configurable shared domain-mode vhost ports (default `80/443`, live-rebindable to unprivileged ports such as `8080/8443`), custom route prefixes (automatically honored by `{{.ClickURL}}` / `{{.QRCodeURL}}` template variables), multi-mount sub-paths (secondary scenarios, static decoys like `/robots.txt`, redirects), **allowlisted callback capture rules** (with configurable CORS policies, body byte caps, automatic sensitive-key redaction, and `?t=` attribution), custom response headers & decoy fallback, CIDR / offline GeoIP / active time-window access policies with a side-effect-free simulator (`POST /api/site-services/{id}/simulate`), and integrated **Cloudflare Quick / Named Tunnels** configurable right in the Create/Edit Site dialog (with AES-256-GCM encrypted Connector Token persistence, `TUNNEL_TOKEN` env injection, and site lifecycle auto-start/stop)—with atomic hot reload for site config and TLS certificates while running.
- **Hashed token storage & revocation**: Only SHA-256 hashes are persisted in SQLite while an in-memory cache absorbs >95% of hot-path reads; revoking or archiving invalidates tokens immediately.
- **Anti-gateway & scanner noise reduction**: Built-in detection flags vulnerability scanners, URL sandboxes, secure email gateways (Mimecast / Proofpoint / Microsoft Defender / EOP, etc.), IM link preview bots (Slackbot / Discordbot / WhatsApp, etc.), and empty/abnormally short User-Agents, routing blocked or invalid hits to `drop_events` for audit review so gateway prefetching never inflates click rates.
- **Hot/cold event tiering**: 90 days after a campaign completes, background batching moves `campaign_events` into `campaign_events_archive`; all analytics, timelines, and exports transparently `UNION` both tables to keep the hot table lean with zero UX impact.

---

### 6. Multi-Page Interactive Scenario Engine, Sandbox Dry-Run, and Custom Form Capture

Modern drills require authentic multi-step chains (e.g., *SSO Login → "Invalid password" re-prompt → SMS/OTP verification → Security education landing page*):

- **Visual state-machine authoring**: React Flow directed-graph editor supporting **6 page types** (`form`, `static`, `redirect`, `delay`, `external`, `proxy`), **4 trigger types** (`form_submit`, `button_click`, `auto_timer`, `page_load`), **nested boolean condition trees** (`and / or / not`, regex, range, cross-field comparisons), and **6 actions** (`navigate`, `landing`, `end_flow`, `redirect`, `alert`, `webhook`).
- **Session access policies (`access_policy`)**: Choose between `visited_or_current` (default; allows revisiting completed steps), `current_only` (strict lock-step), and `open` (free navigation), plus `completion_path` to route returning visitors directly to an awareness page after completion.
- **Zero-boilerplate runtime injection & visual page tracking configurator**: Authors write standard HTML `<form>`, `<a>`, download links, and `name="..."` attributes (plus `data-flow-navigate="/path"` for button navigation) without custom JS. The page editor automatically scans links, downloads, buttons, and inputs so operators can pick blacklist/whitelist policies, toggle individual items, define CSS/URL rules, attach custom labels, and star conversion goals (or use inline `data-no-track` / `data-track-goal` attributes) while keeping HTML clean.
- **Template Hub (`/kits`)**: Unified library managing built-in test fixtures alongside team-created complete bundles (email + scenario), standalone email templates, standalone multi-page scenarios, and starter page presets with one-click instantiation, campaign packaging, and JSON import/export.
- **Dual-view custom form capture & optional server-side password redaction**: Accepts arbitrary field names without rigid schemas; automatically masks sensitive fields (passwords/OTP/secrets) with **per-field reveal toggles** inside the detail drawer; supports campaign- and page-level **Redact Passwords (`redact_passwords`)** switches (**default OFF** for new campaigns; when enabled for strict compliance, replaces password values with `[REDACTED]` server-side before persistence while preserving funnel counts and alerts); offers both **By Target** and **By Submission** views with per-page slicing.
- **Snapshot hot-publish + in-memory sandbox dry-run**:
  - Static graph validator flags missing entry points, dead ends, and invalid targets (blocking errors) as well as orphan pages and loops (warnings); published immutable snapshots (`scenario_published_snapshots`) allow live sites to hot-publish updates without interrupting active visitors.
  - In-memory sandbox simulator tests target email interpolation, form submits, alert modals, conditional branches, timers, and **live link/download tracking rule verification** **without starting a landing site or writing production data**; paired with AI style-preset scenario generation, undo/redo (with 2 MiB history budget), and local draft recovery.

---

### 7. Two-Stage EXE Payload Builds and Beacon Callback Attribution

For authorized red-team and attachment drills evaluating endpoint execution risk:

- **High-speed two-stage compilation (Payload Builder)**: Compiles a reusable base binary once per template via MinGW, then patches per-target slots in **microseconds** to produce unique EXE payloads per recipient—automatically falling back to full compilation if a custom template omits slot markers; includes a policy-controlled TCP connectivity probe (`POST /api/exetools/check-connectivity`).
- **Composable post-processing pipeline**: Supports anti-VM checks, payload encryption, PDF bundling, PE icon/resource/manifest patching, RLO, code signing, and ZIP packaging, alongside a standard built-in C++ beacon template (compile-time derived key obfuscation of the callback library's strings, and stripped symbols).
- **Encrypted beacon callbacks & attribution (Callback Manager)**: Multi-port self-signed TLS callback listeners with auto-recovery across restarts; payload-to-listener traffic uses **TLS + RSA-wrapped session keys + AES-GCM framing** with GCM-authenticated `session/seq` anti-replay and strict path/extension allowlists for evidence files. Every checking-in host and screenshot maps directly back to `(campaign, target)`.

---

### 8. Review Analytics, Tri-Format Reports, and Verifiable Cold Archives

- **Multi-dimensional analytics**: Per-campaign funnels (including standalone file-download conversion), in-page link & download hotspot rankings (`GET /api/campaigns/{id}/link-stats`), scenario branch conversions, and human-readable per-target timelines; cross-campaign comparisons (`/api/analytics/campaigns/compare`) and longitudinal org-unit risk trends (`/api/org-units/{id}/risk-trend`).
- **Native multi-format reports**: Generates **PDF**, **standalone self-contained HTML** (previewable inline inside a sandboxed console iframe with interactive filters), **Word (`.docx`, zero-dependency native Go OOXML)**, and **JSON** from a single data source, complete with high-DPI charts, landing-page link/download hotspot tables, ATT&CK mappings (including `T1204.002`), and remediation advice—**strictly redacting plaintext password fields across all formats**.
- **Verifiable cold archiving & restore**:
  - Completed or cancelled campaigns archive in one click into a server-side & downloadable ZIP containing `manifest.json`, full PDF report, per-table CSVs, evidence files, and **per-file SHA-256 checksums**.
  - Once verified, heavy online tables are pruned and SQLite runs `VACUUM` to reclaim disk space; archived campaigns no longer skew active person risk scores.
  - Restores from either the server copy or an uploaded ZIP (with per-file and total size limits against ZIP bombs), keeping previously revoked tracking tokens revoked so historical links can never accidentally reactivate.

---

### 9. Live SOC War Room: Single-Viewport Command Cockpit and Signal-Pure Aggregation

Designed for SOC wallboards and conference-room projection during live exercises, PHISHGUARD includes a dedicated **1920×1080 single-viewport Live SOC War Room** that surfaces full-funnel drill telemetry without vertical scrolling:

- **Tactical HUD cockpit layout**: Built with a 3-wing title header, HUD corner brackets, and isolated 1-second clocks decoupled from panel re-renders, topped by a 5-card KPI strip tracking delivery progress, open rate, click/QR rate, credential submit rate, and beacon callbacks.
- **Full-funnel visual telemetry**:
  - **Orbital Threat Reactor**: Computes a live 0–100 composite exposure risk index alongside risk tier and median time-to-click / time-to-submit;
  - **6-Stage Kill-Chain Conduit**: Renders GPU-composited conversion bars across *Delivered → Opened → Clicked/QR → Downloaded → Submitted → Payload Executed*;
  - **Monotone Spline Pulse Waveform**: Zero-dependency SVG area chart plotting smooth open, click, and submit activity curves;
  - **Department Risk Leaderboard & GeoIP / Client Profile**: Ranks top exposed departments alongside offline `ip2region` geographic hotspots and OS/client donut breakdowns;
  - **Live Masked Threat Feed**: Filterable by all/submit/click/open with projector privacy masking enabled by default (masking emails and IPs), subtle entry highlights, and an optional Web Audio dual-tone chime on new credential submissions;
  - **Bottom Wave & Shield Dock**: Tracks active/pending/completed waves, next scheduled wave time, and live scanner-filtered, duplicate-blocked, and blocklist counters.
- **120fps GPU compositing, hotkeys & SSE live push**: All HUD animations stay on GPU-composited properties (`scaleX` bars, zero-re-render DOM-ref `AnimatedNumber`, batched 6-pass Canvas particles, automatic background-tab pause for rAF/intervals/SSE); supports `F` (fullscreen), `P` (privacy mask toggle, default on), `M` (audio chime toggle), `Space` (pause/resume live motion), and `R` (manual refresh); driven by topic-scoped SSE invalidation with automatic polling fallback on disconnect.
- **Heartbeat-flood-immune backend aggregation**: `GET /api/campaigns/{id}/war-room` executes per-stage high-signal queries across the 9 core event types (`email_sent`, `email_opened`, `link_clicked`, `qr_scanned`, `page_link_clicked`, `file_downloaded`, `form_submitted`, `flow_completed`, `payload_executed`) so high-frequency `page_heartbeat` / `input_*` telemetry can never crowd out conversion signals, excludes suspected scanners from first-submit metrics, and serves concurrent wallboards from a `singleflight` read cache.

---

## Performance Architecture and Memory Governance

To sustain multi-thousand-target drills, high-concurrency victim ingress, and 120fps live SOC wallboards inside a **single pure-Go binary with zero external dependencies**, PHISHGUARD enforces five full-stack performance and memory governance layers:

- **SQLite Storage, TX Statement Cache & Lean RAM Budget**: Separated WAL reader pool (`max(4, min(8, NumCPU))`, 5-minute idle eviction, 16 MiB writer / 6 MiB reader page caches—keeping steady-state page cache RSS to **~40–64 MiB**), 512-entry global prepared statement cache plus **per-transaction `txState` statement caching** (compiling each batch SQL once), 7 additional hot-path composite indexes, single-pass CTE funnel queries, and 8 ms micro-batched async writes.
- **Zero-Full-Heap GeoIP, Streaming Fonts & Soft Memory Limit**: Offline `ip2region` uses a **512 KiB VectorIndex + `file.ReadAt`** with pooled 64 KiB segment buffers (eliminating ~118 MiB heap pinning while supporting Windows-safe hot reload/removal); PDF fonts stream via `sfnt.ParseReaderAt`; EXE base cache enforces a `48 MiB` LRU byte cap; runtime sets `debug.SetMemoryLimit(512 MiB)` by default (respecting `GOMEMLIMIT` and configurable via `FISHTOOL_MEM_LIMIT`).
- **Drill Plane & Victim Hot Paths**: Sharded low-contention Guard rate limiters, precompiled lock-free Flow expressions with session-hash and password-field caching, zero-copy ASCII script injection, pooled Gzip-4 HTML responses, ETag-before-disk asset serving, lock-free SiteHost vhost dispatch, and Aho-Corasick DFA scanner detection.
- **Management API, Streaming Exports, SSE & Zero-Heap Precompressed SPA**: `singleflight` `ReadCache` with selective event invalidation; build-time concurrent `.br` (q11) + `.gz` (l9) precompression streamed directly from `embed.FS` `.rodata` via pooled 32 KiB buffers (`br > gzip > raw`, **0 MiB** Go heap overhead); O(1)-RAM paginated streaming CSV exports; 6-worker concurrent global search; and topic-indexed pre-framed SSE fan-out.
- **120fps GPU Frontend & Slim Initial Bundle**: Vite 8 (Rolldown) chunk coalescing + lazy modals + decoupled login entry yield an **8-file initial preload (135.8 KB Brotli / 157.5 KB Gzip)** with zero `radix-*`, `cmdk`, `DataTable`, `CodeMirror`, or `xyflow` on first paint, and a **917.2 KB Brotli** total embedded bundle (**-22.4%** vs. prior Gzip); War Room runs GPU-composited with zero-re-render `AnimatedNumber` and pauses rAF/intervals/SSE while hidden; `useVirtualWindow` virtualizes large tables, org trees, roster diffs, and live feeds.

| Layer | Key Optimization & Measured Result | Highlights / vs. Prior Baseline |
| :--- | :--- | :--- |
| **SQLite Storage & RAM** | `4–8` readers · `16/6 MiB` page cache · tx `stmtCache` | Steady-state page cache RSS **~40–64 MiB** (down from ~288–544 MiB); `GetPersonRiskProfile` **0.527 ms (56×)**, `GetCampaignFunnel` **2.93 ms (8.6×)** |
| **GeoIP / Fonts / Process** | 512 KiB VectorIndex `ReadAt` · font `ReaderAt` · `GOMEMLIMIT=512MiB` | Eliminates ~118 MiB GeoIP + ~45 MiB font heap copies; 48 MiB EXE base cap |
| **API, SSE & Search** | `WarRoomCold` **3.57 ms** / cache hit **39.6 ns** · `BrokerFanOut128` **5.38 µs** | 6-worker concurrent global search; O(1)-RAM streaming CSV exports |
| **Embedded Assets** | 135 precompressed `.br`/`.gz` pairs streamed from `.rodata` | **917.2 KB Brotli** total (**-22.4%**); Go heap copy **4.73 MiB → 0 MiB** |
| **Victim Ingress** | `GuardAllow` **20.5 ns** · `VhostDispatch` **48.7 ns** · `PixelOpen` **201 ns** | 8 ms batched async writer + ETag-before-disk + pooled Gzip-4 HTML |
| **Reports & EXE Build** | `RenderPDF` **3.95 ms (24×)** · `RenderDOCX` **26.3 ms (30×)** · patch **45.3 µs** | `singleflight` cold compile dedup; per-target dynamic PDF/DOCX/ICS rendering |
| **Frontend Bundle** | Initial preload: **8 files / 135.8 KB Brotli (157.5 KB Gzip)** | Zero `radix-*`/`cmdk`/`DataTable`/`CodeMirror`/`xyflow` on first load; build **~1.2 s** |
| **Frontend 120fps UI** | GPU-composited War Room + zero-`setState` counters + hidden-tab pause | Site-wide `React.memo` `DataTable`; debounced editors + 2 MiB history cap + FNV-1a drafts |

---

## Security Baseline and Engineering Trade-offs

| Dimension | Implementation & Rationale |
| :--- | :--- |
| **Management plane hardening & legal notices** | Random admin path (`/manage-<random>`), single admin account (initial credentials printed once at startup), mandatory sign-in authorization checkbox with built-in bilingual *Disclaimer & Terms / Data & Privacy / AGPL-3.0* modal (accessible from Login, sidebar footer, and System Settings), dual IP + account login rate limits, CSP (inline script hash allowlist), `X-Frame-Options`, native TLS (auto-enabling `Secure` cookies and HSTS) |
| **Outbound SSRF defense (`safeweb`)** | Webhooks, reverse proxies, and alert notifications share one dial-time validator: re-resolves DNS on dial and connects directly to the verified IP, blocking DNS rebinding as well as loopback, private ranges, `0.0.0.0/8`, CGNAT/cloud metadata `100.64.0.0/10`, `240.0.0.0/4`, NAT64, and IPv4-mapped IPv6 addresses (LLM endpoints and Payload Builder connectivity probes allow local/intranet targets by default for lab drills and can each be restricted to public-only in System Settings) |
| **Secrets & master key** | SMTP passwords, LLM API keys, DKIM private keys, webhook secrets, and Cloudflare Named Tunnel Connector Tokens are sealed at rest with local `master.key` (AES-256-GCM); offline `fishtool rotate-master-key` atomically rotates and re-verifies all secrets |
| **Reverse proxy trust boundary** | Forwarded headers are untrusted by default; `X-Forwarded-For` is honored only for CIDRs explicitly declared via `-trusted-proxies` or System Settings |
| **Time & timezone model** | All persisted timestamps and scheduler `run_at` values are **UTC epoch milliseconds** (immune to DST and cross-timezone skew); UI display, schedule pickers, SMTP pool `daily_cap` midnight resets, calendar buckets, and report filenames default to **UTC+8 (`Asia/Shanghai`)** (configurable via `timezone` in `data/config.toml`) |
| **Versioned SQLite migrations & stamp guard** | Canonical `schema.sql` baseline + versioned incremental migrations (`schema_migrations` v1 → v11) + `schema_stamp` integrity check, enabling automatic in-place upgrades from `v2.12.0+` verified by `TestBaselineSchemaMatchesFullMigrationPath` |
| **Privacy redaction, retention & 4-channel alerts** | New campaigns default to `redact_passwords=0` and `auto_cleanup=false` (never silently deleting drill data; background tasks perform only non-destructive `PRAGMA optimize` / `incremental_vacuum` and expired session cleanup); optional server-side password redaction, CSV formula-injection sanitization, online DB snapshots, and **Feishu / WeCom / DingTalk / Generic Webhook** alerts |

---

## CLI Flags, Reverse Proxy, and Maintenance

### CLI Entrypoints

```text
fishtool [-addr 0.0.0.0:8080] [-data-dir data] [-db-path ""] [-dev]
         [-log-level info] [-trusted-proxies ""] [-tls-cert ""] [-tls-key ""] [-version]
fishtool version
fishtool rotate-master-key --data-dir <data-dir>
```

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-addr` | `0.0.0.0:8080` | Management plane listen address |
| `-data-dir` | `data` | Runtime data directory (DB, `master.key`, attachments, evidence, archives, certs, daily rotating logs) |
| `-db-path` | `<data-dir>/fishtool.db` | Custom SQLite database file path |
| `-dev` | `false` | Development mode (disables embedded frontend serving) |
| `-log-level` | `info` | Log level: `debug` / `info` / `warn` / `error` |
| `-trusted-proxies` | empty | Trusted reverse proxy IP/CIDR list (also hot-updatable in System Settings, which takes precedence) |
| `-tls-cert` / `-tls-key` | empty | Native TLS certificate and private key for the management plane (must be provided as a pair) |
| `-version` / `version` | `false` | Print version, commit, build time, and platform info, then exit |
| `FISHTOOL_MEM_LIMIT` (env) | `512MiB` | Go runtime soft memory limit (respects `GOMEMLIMIT`; accepts `512MiB`, `1GiB`, or `off`) |

### Nginx Reverse Proxy Reference

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Host $host;
}
```

### Admin Password Maintenance & Backups

- **Online password change**: After signing in, click **Change Password** at the bottom of the sidebar (`POST /api/auth/change-password`). Issues a fresh session and revokes all other browser sessions; MCP intentionally does not expose password changes.
- **Offline / emergency password reset**: Zero-dependency Python 3 script (requires stopping the service by default and automatically backs up the DB):
  ```bash
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --confirm-stopped
  # Online mode (existing cached sessions may remain valid for up to 30 seconds):
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --online
  ```
- **Backup & upgrade**: The `data/` directory holds `fishtool.db`, `master.key`, `config.toml`, `attachments/`, `evidence/`, `archives/`, `site_assets/`, `certs/`, `geoip/`, and `tools/`. Online consistent snapshots can be downloaded via **Settings → Runtime Overview** (`POST /api/settings/db/backup`); PHISHGUARD supports automatic versioned incremental migrations (v1 → v11) from `v2.12.0+`—always back up the entire directory before upgrading, see [docs/backup-restore.md](docs/backup-restore.md).

---

## Tech Stack, Directory Layout, and Testing

| Layer | Core Technologies |
| :--- | :--- |
| **Backend** | Go 1.25 · Standard library `net/http` · Pure-Go SQLite (`modernc.org/sqlite`) |
| **Frontend (`frontend`)** | React 19 · TypeScript 6 · Vite 8 (Rolldown) · Tailwind CSS 4 · TanStack Query / Table · Radix UI · React Router 7 · React Flow · CodeMirror 6 · Zero-dependency SVG charts |
| **Packaging & Versioning** | `go:embed` single binary · Multi-stage Dockerfile · Root `VERSION` single source of truth (`deploy/scripts/sync-version.mjs`) |

```text
├── VERSION                    # Single source of truth for monorepo version
├── LICENSE                    # GNU AGPL-3.0 license
├── SECURITY.md                # Vulnerability reporting & authorized-use boundaries
├── backend/
│   ├── cmd/fishtool/          # Server CLI (including version / rotate-master-key)
│   ├── cmd/genapitypes/       # Go wire types → TypeScript contract generator
│   ├── internal/
│   │   ├── api/               # Admin router, middleware, DTOs & resource handlers
│   │   ├── mcp/               # Built-in MCP: JSON-RPC + 19 groups / 245 tools (compact mode, Resources/Prompts)
│   │   ├── service/           # campaign / mailer / sitehost / flow / docgen / beacon /
│   │   │                      #   exebuild / exetools / notification / events / llm
│   │   ├── store/             # SQLite persistence (WAL reader pool + tx stmtCache + migrations v1–v11)
│   │   ├── domain/            # Domain models and state invariants
│   │   ├── redact/ csvutil/   # Server-side password redaction & CSV formula sanitization
│   │   ├── frontend/          # go:embed precompressed (.br/.gz) zero-heap frontend serving
│   │   └── config/ crypto/ auth/ geoip/ report/ version/
│   └── pkg/                   # i18n, validator, safeweb, apperr, qrcode…
├── frontend/src/              # Embedded console (modules, design system, API contracts, i18n)
├── skills/                    # AI client Agent Skills (phishguard-mcp-ops)
├── deploy/                    # Dockerfile, compose, build/test/version-sync/password scripts
├── docs/                      # Operations, scheduling, MCP, API & architecture docs
└── dist/                      # Local build & distribution artifacts (gitignored)
```

### Running Tests

```bash
# Full backend test suite (version lockstep, routes, contract freshness, scheduler/guard/sandbox/archive)
cd backend && go test ./...

# Frontend full guard suite (typecheck + ESLint + dead-exports + Vitest + production build)
cd frontend && npm run typecheck && npm run lint && npm run check:dead-exports && npm test && npm run build

# Convenience scripts (Bash / PowerShell)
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
| [docs/mcp.md](docs/mcp.md) | MCP endpoint, token scopes, call statistics, tool groups (19 groups / 245 tools), and error contracts |
| [docs/agent-setup.md](docs/agent-setup.md) | Executable playbook for AI agents bootstrapping an instance from scratch |
| [skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) | Standardized Agent Skill (7-step drill SOP and template/site/SMTP/MCP guardrails) |
| [docs/api-contract.md](docs/api-contract.md) | HTTP API conventions (RFC 9457 problem details, idempotency keys, optimistic locking) |
| [docs/backup-restore.md](docs/backup-restore.md) | Backup, restore, migration, and cold-archive bundle specification |
| [docs/architecture-i18n-and-time.md](docs/architecture-i18n-and-time.md) | Architecture conventions, bilingual i18n, default UTC+8 time model, and contract generation |
| [docs/custom-cpp-template.md](docs/custom-cpp-template.md) | Guide for authoring custom C++ payload templates |
| [docs/postprocess-step-guide.md](docs/postprocess-step-guide.md) | Guide for extending EXE post-processing pipeline steps |
| [CHANGELOG.md](CHANGELOG.md) | Release changelog |
| [SECURITY.md](SECURITY.md) | Security policy, vulnerability reporting, and deployment security baseline |

---

## Compliance and Disclaimer

PHISHGUARD (fishtool) is a dual-use security awareness and phishing simulation platform—comparable in purpose to GoPhish—intended **solely for explicitly authorized** enterprise security training, internal phishing drills, red-team exercises, and security research.

Before deploying or operating this software, you must confirm and comply with the following terms:

- **Prior written authorization**: Only run simulations against systems, domains, and personnel for which you hold **explicit prior written authorization** from the target organization.
- **Legal compliance**: Strictly obey all applicable cybersecurity, data protection, privacy, and anti-fraud laws in your jurisdiction.
- **Internal sign-off & minimal impact**: Complete internal compliance approvals (Security, Legal, HR) prior to every drill, safeguard collected drill data, and never use this software for unauthorized attacks, credential theft, or malicious distribution.
- **Use at your own risk**: This software is provided **"AS IS"** without warranty of any kind, express or implied. Users bear sole legal responsibility for any unauthorized use, misconfiguration, misuse, or direct/indirect damages; the authors and contributors assume zero liability.

To report security vulnerabilities, please refer to [SECURITY.md](SECURITY.md).

---

## License

Copyright © 2026 `meeee11`.

This project is licensed under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)**.

- You are free to use, study, modify, and distribute this software.
- If you distribute modified versions—or make a modified version accessible to users over a network as a hosted service (SaaS)—you must release the corresponding source code under AGPL-3.0 and retain all copyright and license notices.
- See the root [LICENSE](LICENSE) file for the full license text.

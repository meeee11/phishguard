# Build context is the repository root:
#   docker build -f deploy/Dockerfile -t phishguard .
#
# Base images are overridable build args so a deployment can pin the exact
# digest it audited without editing this file:
#   docker build -f deploy/Dockerfile \
#     --build-arg NODE_IMAGE=node:22-alpine@sha256:<digest> \
#     --build-arg GO_IMAGE=golang:1.25-alpine@sha256:<digest> \
#     --build-arg RUNTIME_IMAGE=debian:bookworm-slim@sha256:<digest> -t phishguard .
# Tags alone are mutable (a re-push under the same tag changes what you build),
# so pinning digests is the recommended practice for anything you ship; the
# defaults stay tags so a plain `docker build` keeps working.
ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.25-alpine
ARG RUNTIME_IMAGE=debian:bookworm-slim

# ── Stage 1: Frontend build ────────────────────────────────────────────
FROM ${NODE_IMAGE} AS frontend
WORKDIR /src/frontend
COPY VERSION /src/VERSION
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci
COPY frontend/ ./
RUN npm run build:embed
# Vite outDir (../backend/internal/frontend/frontend_dist) resolves to
# /src/backend/internal/frontend/frontend_dist inside this stage.

# ── Stage 2: Backend build ──────────────────────────────────────────────
FROM ${GO_IMAGE} AS backend
ARG GIT_COMMIT=""
ARG BUILD_TIME=""
ARG GIT_DIRTY=""
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /src/backend/internal/frontend/frontend_dist ./internal/frontend/frontend_dist/
COPY VERSION /tmp/VERSION
# -trimpath keeps the builder's absolute paths (and its username) out of the
# shipped binary; see deploy/scripts/build.sh for the same flag and reasoning.
RUN RAW_VERSION=$(tr -d ' \t\r\n' < /tmp/VERSION) && \
    RAW_VERSION=${RAW_VERSION#v} && \
    echo "$RAW_VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+([-.+][0-9A-Za-z.-]+)*$' && \
    VERSION="v${RAW_VERSION}" && \
    STAMP_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}" && \
    LDFLAGS="-s -w -X phishguard/internal/version.Version=${VERSION} -X phishguard/internal/version.BuildTime=${STAMP_TIME}" && \
    if [ -n "${GIT_COMMIT}" ]; then LDFLAGS="${LDFLAGS} -X phishguard/internal/version.Commit=${GIT_COMMIT}"; fi && \
    if [ -n "${GIT_DIRTY}" ]; then LDFLAGS="${LDFLAGS} -X phishguard/internal/version.Dirty=${GIT_DIRTY}"; fi && \
    echo "Version: ${VERSION}" && \
    CGO_ENABLED=0 go build -trimpath -ldflags="${LDFLAGS}" -o /phishguard ./cmd/phishguard

# ── Stage 3: Runtime base (no C++ toolchain) ───────────────────────────
FROM ${RUNTIME_IMAGE} AS runtime-base
RUN set -eux; \
    apt-get update; \
    # fonts-noto-cjk supplies system glyphs for the PDF report renderer.
    pkgs="ca-certificates tzdata fonts-noto-cjk curl"; \
    apt-get install -y --no-install-recommends $pkgs; \
    rm -rf /var/lib/apt/lists/*
ENV TZ=Asia/Shanghai
# Run as an unprivileged user. /data is created and chowned BEFORE the
# VOLUME declaration so a fresh volume inherits phishguard ownership —
# otherwise the runtime user cannot write into a root-owned volume.
RUN useradd --system --uid 10001 --no-create-home phishguard \
    && mkdir -p /data && chown -R phishguard:phishguard /data
COPY --from=backend /phishguard /usr/local/bin/phishguard
# 8080 is the admin console. 80/443 are the shared virtual-host listeners that
# domain-mode landing pages bind on first use; a port-mode site binds whatever
# port its record says, and beacon listeners their own. Publish the ports you
# actually use — see deploy/docker-compose.yml.
EXPOSE 8080 80 443
VOLUME ["/data"]
# /healthz is the unauthenticated liveness probe (server root, not the
# admin path), so a plain curl is enough. Exec form only: appending a shell
# `|| exit 1` here makes the line unparseable as JSON and leaves the container
# permanently unhealthy. curl -f already exits non-zero on HTTP >= 400.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["curl", "-fsS", "http://127.0.0.1:8080/healthz"]
USER phishguard
ENTRYPOINT ["phishguard"]
CMD ["-addr", "0.0.0.0:8080", "-data-dir", "/data"]

# ── Stage 4: Slim runtime — selected with `--target runtime-slim` ───────
# Same image as below minus the C++ cross-compiler. The in-app EXE builder
# shells out to g++-mingw-w64, so the default image ships a complete C++
# toolchain inside a network-facing container: it is what lets a code template
# read build-host files at compile time, and it is by far the largest attack
# surface in the runtime image. Deployments that build payloads elsewhere (or
# do not use EXE attachments) should use this target:
#   docker build -f deploy/Dockerfile --target runtime-slim -t phishguard .
FROM runtime-base AS runtime-slim

# ── Stage 5: Default runtime (runtime-base + MinGW) ─────────────────────
# Last stage = what a plain `docker build` produces, so existing deployments
# keep in-app compilation.
FROM runtime-base AS runtime
ARG INSTALL_MINGW=1
USER root
RUN set -eux; \
    apt-get update; \
    if [ "$INSTALL_MINGW" = "1" ]; then \
        apt-get install -y --no-install-recommends g++-mingw-w64-x86-64 g++-mingw-w64-i686; \
    fi; \
    rm -rf /var/lib/apt/lists/*
USER phishguard

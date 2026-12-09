# =============================================================================
# kora Frontend — multi-stage Docker build
# =============================================================================
#
# Build context: frontend/  (self-contained pnpm workspace)
#
# Usage (from repo root):
#   docker build -t kora-frontend:latest \
#     --build-arg NEXT_PUBLIC_APP_URL=https://local.runkora.io:8443 \
#     frontend/
#
# NEXT_PUBLIC_APP_URL must be provided as a build arg because Next.js inlines
# NEXT_PUBLIC_* variables into the client-side JavaScript bundle at build time.
# It is also injected at runtime via the kora-frontend-config ConfigMap for
# server-side code that reads process.env.NEXT_PUBLIC_APP_URL directly.
# =============================================================================

# ── Stage 1: deps ─────────────────────────────────────────────────────────────
# Install all workspace dependencies with a frozen lockfile.
# Separated from the build stage so Docker layer caching skips re-installs
# when only source files change (not package.json or pnpm-lock.yaml).
# deps and builder run on the build platform, and only the runner stage builds
# per target. The standalone output traces sharp for /_next/image, so pnpm
# installs its linux musl binaries for both image architectures.
FROM --platform=$BUILDPLATFORM node:24-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5 AS deps

WORKDIR /app

# Enable corepack and pin pnpm to the version locked in package.json.
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./

# Copy workspace package manifests before installing so pnpm can resolve the
# @runkora/hades workspace dependency without copying all source files.
COPY src/packages/hades/package.json ./src/packages/hades/

RUN --mount=type=cache,target=/root/.local/share/pnpm/store/v3 \
    corepack prepare pnpm@10.32.1 --activate && \
    pnpm install --frozen-lockfile --os=linux --cpu=x64 --cpu=arm64 --libc=musl

# ── Stage 2: builder ──────────────────────────────────────────────────────────
# Copy all source files and produce a standalone Next.js build.
FROM deps AS builder

WORKDIR /app

COPY . .

# NEXT_PUBLIC_APP_URL is inlined into the client bundle at build time.
ARG NEXT_PUBLIC_APP_URL=https://local.runkora.io:8443
ENV NEXT_PUBLIC_APP_URL=${NEXT_PUBLIC_APP_URL}

# The release tag the image is built for, shown in the sidebar.
ARG KORA_VERSION=dev
ENV NEXT_PUBLIC_KORA_VERSION=${KORA_VERSION}

# KORA_API_URL and BFF_SESSION_SECRET are server-side only, but Next.js
# evaluates server modules during `next build` to collect page data, so they
# must be present at build time to pass validation. These placeholder values
# are never used at runtime — the real values are injected via the
# kora-frontend-config ConfigMap and kora-frontend-secrets Secret.
ARG KORA_API_URL=http://kora-identity.kora-system/api/v1
ARG INFERENCE_GATEWAY_URL=http://kora-inference-gateway.kora-system/v1
ARG POLICY_GATEWAY_URL=http://kora-policy-service.kora-system:8084/v1
ARG POLICY_SERVICE_URL=http://kora-policy-service.kora-system/api/v1
ARG KORA_AGENTS_URL=http://kora-agents.kora-system
ARG KORA_TRIGGERS_URL=http://kora-triggers.kora-system/api/v1
ARG TOOL_GATEWAY_URL=http://kora-tool-gateway.kora-system
ARG SKILLS_SERVICE_URL=http://kora-skills-service.kora-system:8098/v1
ARG KORA_EVENTS_URL=http://kora-events.kora-system:8099/v1
# hadolint ignore=DL3025
# BFF_SESSION_SECRET is a placeholder value only — Next.js evaluates server
# modules at build time to collect page data, so the variable must be present
# to pass validation. The real secret is injected at runtime via the
# kora-frontend-secrets Kubernetes Secret and never baked into the image.
ARG BFF_SESSION_SECRET=build-time-placeholder-not-used-at-runtime
ENV KORA_API_URL=${KORA_API_URL} \
    INFERENCE_GATEWAY_URL=${INFERENCE_GATEWAY_URL} \
    POLICY_GATEWAY_URL=${POLICY_GATEWAY_URL} \
    POLICY_SERVICE_URL=${POLICY_SERVICE_URL} \
    KORA_AGENTS_URL=${KORA_AGENTS_URL} \
    KORA_TRIGGERS_URL=${KORA_TRIGGERS_URL} \
    TOOL_GATEWAY_URL=${TOOL_GATEWAY_URL} \
    SKILLS_SERVICE_URL=${SKILLS_SERVICE_URL} \
    KORA_EVENTS_URL=${KORA_EVENTS_URL} \
    BFF_SESSION_SECRET=${BFF_SESSION_SECRET}

# Standalone output traces all runtime dependencies and produces a self-contained
# server.js entry point — no separate node_modules install needed in the runner.
ENV NEXT_OUTPUT=standalone

RUN pnpm build

# Bundle the theme validator the chart's init container runs as /app/validate-theme.mjs.
RUN node scripts/bundle-validate-theme.mjs

# ── Stage 3: runner ───────────────────────────────────────────────────────────
# Minimal production image — only the standalone output, static assets, and public dir.
FROM node:24-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5 AS runner

WORKDIR /app

# Non-root user matching uid/gid 65532 used by all other kora service containers.
RUN addgroup --system --gid 65532 kora && \
    adduser  --system --uid 65532 --ingroup kora kora

# Standalone output: server.js, traced node_modules and validate-theme.mjs.
COPY --from=builder --chown=kora:kora /app/.next/standalone ./

# Static assets must be copied separately — standalone output does not include them.
COPY --from=builder --chown=kora:kora /app/.next/static ./.next/static

# Public directory (favicon, robots.txt, etc.).
COPY --from=builder --chown=kora:kora /app/public ./public

USER kora

EXPOSE 3000

ENV PORT=3000 \
    HOSTNAME=0.0.0.0 \
    NODE_ENV=production

CMD ["node", "server.js"]

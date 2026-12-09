# AGENTS.md — DataHarbor

> Guidance for AI coding agents working in this repository.

## Project Overview

Monorepo: Go backend (`app/`) + Vue 3 frontend (`web/`). Root `package.json` uses **npm workspaces**. Both serve over HTTPS in dev.

| Component | Directory   | Port    |
| --------- | ----------- | ------- |
| Backend   | `app/`      | 22000   |
| Frontend  | `web/`      | 5173    |

Dev container: ports 5173 (frontend) and 8081 (backend). Use `forwardPorts` mapping.

---

## Commands

> **Run inside the devcontainer.** All `make`, build, and test commands (`make build`, `make test`, `go build`, `go test`, `npm` workspace installs, etc.) must be executed inside the project devcontainer. The toolchain (Go, Node, golangci-lint, the XRootD fork) is provisioned there; the host shell does not have it on `PATH`. Open the repo in the devcontainer (or `exec` into it) before running any of the commands below.

Run everything from the **repo root** unless noted.

```bash
make deps              # Install all dependencies (Go mod download + npm install)
make dev               # Both servers concurrently (via concurrently)
make dev-backend       # Go run app/. Supports CONFIG_FILE_PATH env var
make dev-frontend      # Vite dev server (uses cert-config.js for HTTPS)

make build             # Full build: backend binary + frontend dist/
make build-backend     # Static binary (CGO_ENABLED=0, ldflags inject Version/GitCommit/BuildTime)
                       # Output: bin/dataharbor-backend
make build-frontend    # web/dist/

make test              # All backend tests with coverage report
make test-race         # Race detection (requires CGO_ENABLED=1 internally)
make test-integration  # Tests in app/test/ only
make test-benchmark    # Benchmarks in app/test/
make test-frontend     # Frontend unit tests (Vitest, web/src/**/*.test.js)

make lint vet fmt      # Code quality (golangci-lint, go vet, go fmt)
make api-lint          # Lint api/openapi.yaml (OpenAPI 3.1)
make api-probe         # Validate a running backend against the spec; see api/README.md
make clean-all         # Remove node_modules, build artifacts, coverage files
```

Single-file Go tests: `cd app && go test ./controller -run TestName -v`

SciTokens config render test (plain bash, also runs in CI):
`./docker/xrootd/scripts/test-render-scitokens.sh`

Run single test package:
```bash
cd app && go test ./config/... -v
```

---

## Architecture

### Backend — Gin REST API (`app/`)

**Module path**: `github.com/AnarManafov/dataharbor/app`

**Middleware pipeline** (order matters):
```
Recovery → CORS → [Debug if cfg.Server.Debug] → TraceRequest → Routes
```

Protected routes add `SessionAuthMiddleware`.

**Entry point**: `main.go` → initializes logger → loads config → calls `route.SetupRouter()`.

**Config loading** (highest precedence first):
1. `DATAHARBOR_*` env vars (`_` separator for nested keys)
2. `--config` CLI flag
3. Auto-detected YAML: `application.yaml`, `application.development.yaml`, etc.
4. Defaults in `config/config.go`

Singletons: `config.GetConfig()`, `common.GetLogger()` (*zap.SugaredLogger), `common.GetXRDClient()`.

**Response pattern** — never call `c.JSON()` directly for API responses:
```go
response.Success(c, data)
response.Error(c, http.StatusBadRequest, "message")
```

**Writing logs** — use `common.GetLogger().Infof(...)`, not `fmt.Print` (allowed only before logger init during startup).

**Never log a credential** — at any level. Do not pass headers, cookies, query strings, full URLs, request or response bodies, tokens, OIDC `state`/`code`, identity-provider responses, or errors from HTTP calls to a log statement directly. Use the helpers in `common/redact.go`: `RedactHeaders`, `RedactBody`, `RedactURL`, `RedactError`, `RedactText`, and `Fingerprint` when two log lines must be correlated by a secret. Never log a prefix, suffix or length of a secret. `controller/log_redaction_e2e_test.go` sends sentinel secrets through the real middleware chain and fails if one reaches the log; extend it when adding an endpoint that handles credentials.

**Frontend serving**: `route/routes.go:SetupRouter` calls `setupStaticFiles()` which searches `web/dist/` via multiple fallback paths. On non-API unmatched routes, serves `index.html` for SPA routing. API 404s return JSON `{"message": "API endpoint not found"}`.

### Frontend — Vue 3 SPA (`web/`)

**Entry**: `src/main.js` creates app with Pinia + Vuex + Vue Router. Fetches `/config.json` at startup to configure runtime settings before mounting. The `VITE_CONFIG_FILE_PATH` env var overrides the config URL.

**Routing**: `src/router/index.js` — history mode. Uses `meta.isPublic` / `meta.requiresAuth`. OIDC callback routes (`/oidc-callback*`) bypass auth checks.

**State**: Vuex 4 (`src/store/index.js`) is active for auth. Pinia is registered but has only a scaffolded `counter.js` store. Don't introduce Pinia stores for new features without deciding architecture.

**API layer**: Two Axios instances exist (`src/api/api.js` primary, `src/api/request.js` secondary). Consolidation is pending. New calls should go in `api.js`.

**Element Plus**: Auto-imported via `unplugin-vue-components` + `unplugin-auto-import`. No manual imports needed.

**Styling**: CSS custom properties with `--dh-*` prefix in `src/styles/theme.css`. SCSS in SFC `<style>` blocks. No Tailwind/ESLint/Prettier. Uses tabs in Go, spaces elsewhere.

**Path alias**: `@` → `src/`

**Version constants**: `__APP_VERSION__`, `__GLOBAL_VERSION__`, `__BACKEND_VERSION__` injected by Vite `define`. Values come from git tags parsed at build time. Falls back to `package.json` version.

**Sass**: Uses `modern-compiler` API (configured in `vite.config.js`). Dart Sass legacy API warnings will fail if you use old import syntax.

**Dev proxy**: Vite proxies `/api` → `https://localhost:22000` with `secure: false`, cookie domain rewrites, and `SameSite=Lax` conversion via `proxyRes` middleware.

---

## API Routes

All under `/api/v1/xrd/`, except auth. Protected routes listed under "Protected".

### Public
```
GET  /health              Health check
GET  /api/health           Health check (alt)
GET  /api/auth/login       Initiate OIDC login
GET  /api/auth/callback    OIDC callback
POST /api/auth/logout      Logout
GET  /api/auth/user        Current user info
```

### Protected
```
GET  /xrd/ls               List directory
GET  /xrd/initialDir       Initial directory path
GET  /xrd/namespaces       Browsable namespaces ([{name, initialDir}])
GET  /xrd/download         Stream file download
GET  /xrd/hostname         XRD server hostname
GET  /xrd/vstat            Virtual FS stats
GET  /xrd/ping             Ping XRD server
POST /xrd/ls/paged         Paginated directory listing
POST /xrd/download/batch   Multi-file tar/gzip archive download

# Upload endpoints (chunked, resumable, SHA-256 verified)
GET    /xrd/upload/limits                  Transfer limits
POST   /xrd/upload/session                 Create upload session
PUT    /xrd/upload/:uploadId/chunk         Upload chunk
POST   /xrd/upload/:uploadId/complete      Complete upload
DELETE /xrd/upload/:uploadId               Abort upload
GET    /xrd/upload/:uploadId/status        Upload status
```

Upload writes require SciToken scopes presented to XRootD server. See `docs/UPLOAD.md`.

---

## Adding New Endpoints

1. Create handler in `controller/`: `func HandlerName(c *gin.Context)`
2. Register in `route/routes.go` under appropriate group (`auth` = public, `v1` = protected)
3. Use `response.Success()` / `response.Error()` for all responses
4. Add co-located `*_test.go` tests — mandatory, not optional
5. Describe the endpoint in `api/openapi.yaml` (the route test fails otherwise)

### Adding Middleware

1. New file in `middleware/`: `func MyMiddleware() gin.HandlerFunc { ... }`
2. Wire into pipeline in `route/routes.go` (order relative to existing middleware matters)
3. Add tests in `middleware/my_middleware_test.go`

---

## Git Conventions

**Commit messages** follow [Conventional Commits](https://www.conventionalcommits.org/):

```text
type(scope): description

[optional body]

[optional footer]
```

- Types in use: `feat`, `fix`, `docs`, `refactor`, `test`, `build`, `ci`, `chore`.
- Scope is the area touched, for example `auth`, `upload`, `config`, `docker`, `cli`.
- Description is imperative, lower case, with no trailing period.
- Reference the issue in the footer as `Refs: GH-<number>`, for example `Refs: GH-85`.
- **One commit per ticket.** Squash work in progress before it reaches `master`. Use
  several commits for one ticket only when they change genuinely different domains.

**Branches and merging**

- Never commit to `master` directly. Work on a branch named `type/issue-short-slug`,
  for example `feat/85-openapi-spec`.
- Implement each ticket in its own git worktree, so parallel work does not share a
  working directory.
- No pull requests and no merge commits. Rebase the branch onto `master`, then
  fast-forward `master` to it. History stays linear.

---

## Key Quirks & Gotchas

1. **XROOTD fork**: `app/go.mod` uses `replace go-hep.org/x/hep => github.com/AnarManafov/hep`. This is a custom fork with TLS/ZTN support. Import path in code is still `go-hep.org/x/hep` — don't change it. Any XHD protocol changes require updating the fork.

2. **In-memory token store**: `controller/auth.go` stores OIDC tokens in a Go map. Not suitable for multi-instance deployments. Tokens can't fit in cookies due to size. Documented limitation.

3. **Two Axios instances**: `src/api/api.js` (primary) and `src/api/request.js` (secondary). They're independent — interceptors on one don't affect the other.

4. **Vuex + Pinia coexist**: Both registered in `main.js`. Vuex handles real auth state. Pinia is only a scaffold. Don't mix them for the same concern.

5. **Frontend tests yes, linting no**: Vitest unit tests exist (`make test-frontend`, files `web/src/**/*.test.js`, config in `web/vitest.config.js`). ESLint/Prettier are still not configured. Be consistent with existing patterns.

6. **CGO disabled for production**: Build uses `CGO_ENABLED=0`. Don't add dependencies requiring CGO. Race tests re-enable it.

7. **SSL everywhere in dev**: Both servers use HTTPS. Dev certs managed via `web/cert-config.js` (frontend) and `app/config/application.development.yaml` (backend). Vite proxy sets `secure: false` to accept self-signed certs.

8. **Always install from root**: `npm install` or `make deps` must run from repo root. Workspaces lock file at root — running only in `web/` causes inconsistencies.

9. **Upload janitor**: `StartUploadJanitor()` fires a periodic goroutine. It's called during `SetupRouter()`, so starting the router initiates the cleanup loop. `StopUploadJanitor(ctx)` ends it; the graceful shutdown in `main.go` calls it after the HTTP drain. It can be started again afterwards.

10. **Backend version vs frontend version**: Different sources. Backend version comes from git tags injected via ldflags at build. Frontend versions come from Vite's `getVersion()` helper which parses `git describe` output for `v*`, `web/v*`, and `app/v*` tag patterns separately. If no tags exist, falls back to respective `package.json` versions.

11. **File path traversal protection**: `validateFilePath()` in `controller/xrd.go` guards all path inputs. Replicate this pattern for new endpoints accepting path parameters.

12. **XRootD user mapping**: `XRD_USER_MAPPING` selects how a token becomes a Unix
    user — `claim` (default, `username_claim = posix_username`) or `mapfile` (opt-in,
    static JSON, enabled with `docker/docker-compose.mapfile.yml`). Both dev and prod
    entrypoints render the single template `docker/xrootd/configs/scitokens.cfg.tmpl`
    through `scripts/render-scitokens-config.sh`; the rendered file is
    `/etc/xrootd/scitokens_rendered.cfg`. The modes are mutually exclusive — the
    SciTokens plugin rejects a token with no `posix_username` before any mapfile rule
    runs, so a hybrid fallback is not possible.

13. **Per-user concurrency limits**: Both uploads and downloads use the shared `common.SlotManager` (`common/slots.go`), which returns an idempotent release handle. Caps come from `xrd.upload.max_concurrent_per_user` and `xrd.download.max_concurrent_per_user`. Uploads take one slot per *session* (batch), shared across all files in that batch.

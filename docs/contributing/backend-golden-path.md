# Backend Golden Path

Add a backend feature end to end. Read [`internal/example/`](../../backend/internal/example/) (the reference feature) and [`internal/triggers/`](../../backend/internal/triggers/) (a real one) alongside this.

Keep each feature independent and share contracts through `internal/platform/`. The egress gateway owns both `egressgw` and `credentials`. See [code-organization.md](../code-organization.md).

## Package layout

```
internal/{feature}/
├── models.go       # feature types
├── repository.go   # storage union and storage errors
├── postgres.go     # pgx/v5 implementation
├── service.go      # business logic
└── handlers.go     # HTTP transport (the api.Controller)
```

`internal/example/` implements exactly this layout, with tests for each layer. Read it alongside this guide.

## 1. Models and sentinel errors

Define package-level sentinel errors alongside the operations that return them. Callers match wrapped errors with `errors.Is`. See [the storage errors](../../backend/internal/example/repository.go) and [the feature types](../../backend/internal/example/models.go).

## 2. Give the service only the storage operations it calls

Start with [service.go](../../backend/internal/example/service.go). The service validates requests and translates storage errors to domain errors. Its private interface is the entire storage dependency of the service.

```go
type userStore interface {
	GetUserByID(ctx context.Context, id string) (*User, error)
	CreateUser(ctx context.Context, user *User) error
}
```

[Repository](../../backend/internal/example/repository.go) combines that interface with profile and batch writes for wiring. Adding another operation there leaves [the two-method fake](../../backend/internal/example/service_test.go) unchanged.

Use explicit SQL through `*storage.Pool` as in [postgres.go](../../backend/internal/example/postgres.go). Map `pgx.ErrNoRows` and unique violations to storage sentinels and wrap unexpected errors with `%w`. For related writes, use `storage.WithTransaction` and pass the callback context to every operation. A batch can use the callback's `pgx.Tx` directly.

The example has a separate schema and produces no product events. In a product feature, keep the mutation and its event in the same transaction. See `AssignPod` in [agents/postgres.go](../../backend/internal/agents/postgres.go) and the [event spine decision](../adr/2026-11-06-event-spine.md).

## 3. Delegate HTTP requests to the service

[handlers.go](../../backend/internal/example/handlers.go) implements `api.Controller` with `GroupedBy`, `Middleware` and `Boot`. Decode with `api.DecodeJSON`, call the service with the request context and map sentinel errors to `api.ErrorResponse`. Use `api.JSON` for successful responses. Keep validation and persistence in their owning layers.

The example has no authentication middleware. Product routes must verify the caller and enforce policy before the action. See the [policy integration tests](../../backend/tests/integration/policy/authz_test.go) for allowed and denied requests.

## 4. Migration

Never hand-write migrations. Generate one per owning binary:

```bash
make migrate-create service=identity name=create_users
```

Fill the generated `-- +goose Up` / `-- +goose Down` in that service's `migrations/` directory. DDL only; `make migrate-lint` enforces the [content rule](../adr/2026-09-10-database-migrations.md). `make redeploy` re-runs the schema hook when migration files changed. `cmd/example` is outside the product schema; its migrations are not part of this flow.

## 5. Wire it into the binary

[main.go](../../backend/cmd/example/main.go) constructs the repository, service and controller in dependency order. Register the controller with `apiServer.Server`.

```go
var repo example.Repository = example.NewPostgresRepository(storage.NewPool(db.Pool()))
service := example.NewService(logger, repo)
controller := example.NewController(logger, service)
```

Config is loaded per-binary with `config.MustLoadService[T]` from `cmd/{service}/config/base.yaml` (+ optional `{env}.yaml`, selected by `APP_ENV`, and the chart-rendered `/etc/kora/config/cmd/{service}.yaml`). No raw viper or yaml.

## 6. Test it

Run the example and architecture tests from `backend/` with `go test ./internal/example ./tests/architecture`. The [handler tests](../../backend/internal/example/handlers_test.go) mount the controller on the real mux with the service and its small fake.

For product SQL changes, run `make test-postgres` locally from the repository root. The example has a separate setup. Apply the Up sections of [its migrations](../../backend/cmd/example/migrations/) to a disposable database, set `KORA_EXAMPLE_TEST_DB_URL` and run `go test -count=1 ./internal/example -run Postgres` from `backend/`.

## Before you commit

```bash
make check
```

`gofmt`, `go vet`, `golangci-lint` (the kora AST + import-ban rules in [AGENTS.md](../../AGENTS.md)), `gitleaks`, `docs-check`, and the tests of the packages you changed, without `-race`. CI is the full gate. It runs the `-race` tests of every package. `make check-all` runs every check locally. Do not add `//nolint`; exceptions are managed centrally in `.golangci.yml`.

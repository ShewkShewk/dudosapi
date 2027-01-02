# dudosapi

Go service that ingests debate tournament data from Tabroom via
`github.com/ShewkShewk/tbapi`, normalizes it into Postgres (sqlc), and publishes
two rendered HTML pages — pairings and school check-in status — to a GCS bucket
that tournament-day displays poll.

Deployed on Cloud Run. The service URL is deliberately not recorded here, because
this repository is public — get it from the GCP console or `gcloud run services
list`.

## Deployment

`.github/workflows/deploy.yml` deploys on every push to `main`: `go vet` and the
full e2e suite, then (in the `prod` GitHub environment) build, push to Artifact
Registry tagged with the commit SHA, and `gcloud run services update --image`.
There is no other trigger — nothing deploys from PRs or other branches.

The vet + test job lives in `.github/workflows/test.yml`, which runs on every
pull request and is called by `deploy.yml` (`workflow_call`) as its first job,
so a merge to `main` is tested once and that run gates the deploy. Change the
test steps there, not in `deploy.yml`. `test.yml` needs no secrets or GCP
access, and must stay that way since it runs on PRs.

- **Keyless GCP auth** via Workload Identity Federation: pool `github`, provider
  `dudosapi`, which only accepts this repo (matched by numeric repository and
  owner id, not name — the repo has been renamed before). It impersonates
  `github-deployer@`, which only jobs in the `prod` environment may do. Never add
  a service-account JSON key as a GitHub secret.
- `github-deployer` holds only `run.developer` on the service,
  `artifactregistry.writer` on the `cloud-run-source-deploy` repo, and
  `serviceAccountUser` on the runtime account `dudos-507@`. No project-level roles.
- **Runtime config is not in the workflow.** The four app env vars are Secret
  Manager references on the service, `TABROOM_API_HOSTNAME` (not a secret; only
  `POST /sections/{id}/start` needs it) is set on it, and the `OTEL_*` telemetry vars (see
  "Telemetry") are set on it too; all survive deploys because only the image
  changes. Change them in Cloud Run, not here.
- The image is built with `--build-arg VERSION=<commit SHA>`, which becomes the
  `service.version` telemetry attribute.
- The workflow reads `GCP_PROJECT_ID`, `GCP_WIF_PROVIDER` and `GCP_DEPLOYER_SA`
  from the `prod` environment's variables.
- The Artifact Registry repo has a cleanup policy keeping the 10 most recent
  versions, so only the last ~10 deploys can be rolled back to by image.
- **Migrations are not run by CI.** Run `./migrate_db.sh prod up` by hand, and
  keep migrations compatible with the code version still serving.

## Telemetry (OpenTelemetry → Grafana Cloud)

`telemetry.go` exports traces and metrics over OTLP/HTTP. It is **off unless
`OTEL_EXPORTER_OTLP_ENDPOINT` is set**, so local runs and the test suite need no
configuration and export nothing; `OTEL_SDK_DISABLED=true` turns it off even with
an endpoint. Everything else is the standard `OTEL_*` variables read by the SDK
and exporters themselves — don't add custom config for what they already cover:

- `OTEL_EXPORTER_OTLP_ENDPOINT` — Grafana Cloud's OTLP gateway URL.
- `OTEL_EXPORTER_OTLP_HEADERS` — `Authorization=Basic <base64 instanceID:token>`.
  A credential: keep it a Secret Manager reference on the service, never in the
  repo or a GitHub secret.
- `OTEL_METRIC_EXPORT_INTERVAL` (ms, default 60000), `OTEL_TRACES_SAMPLER`,
  `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` as needed.

What is instrumented: every route (`otelhttp`, span name and `http.route` are
the `ServeMux` pattern, never the raw path), Postgres (`otelpgx`, spans named
after the sqlc query), the pgx pool stats, Go runtime metrics, and GCS (the
storage client traces itself once a global provider is set), and Tabroom (`tbapi`
instruments its own HTTP client with the global providers; pass the request's
`context.Context` to its methods so its spans nest under the route's).

Deliberate choices, don't undo them without a reason:

- **No global propagator.** Cloud Run's front end injects a `traceparent`
  sampled at Cloud Trace's rate; honoring it would make the parent-based sampler
  drop most traces. Every request is a root span.
- **No per-statement batch spans** (`pgxTracer.TraceBatchQuery` is a no-op). An
  import queues thousands of inserts; the batch itself is still a span.
- **SQL parameters are never recorded**, only statement text: parameters carry
  student names and judge emails, and telemetry leaves GCP. The same goes for
  any attribute or metric label you add — entry codes and ids are fine.
- **Graceful shutdown** in `main.go`: on SIGTERM, drain requests, then flush
  telemetry, inside Cloud Run's 10-second window. With request-based billing,
  CPU is throttled between requests, so periodic metric exports can lag; the
  flush on shutdown is what guarantees the last batch arrives.

## Auth is enforced by Cloud Run IAM, not by this code

**There is deliberately no auth middleware in `routes.go`.** Every handler is
registered unguarded, but the deployed service is not open: Cloud Run rejects
unauthenticated requests at the edge, before they reach the Go process.

Verified 2026-08-01 — an unauthenticated `GET /summary` against the deployed
service returns `403 Forbidden` as an HTML page from Google's front end. (This
app has no 403 path of its own, so an HTML 403 is always the platform, never the
application.)

What this means when working on this code:

- **Do not "fix" the missing auth** by adding a shared bearer token or API key.
  IAM already gives per-identity access, revocation without a redeploy, and
  Cloud Audit Logs. A static secret in `.env` would be strictly less capable and
  one more thing to leak.
- Access is granted through the Cloud Run Invoker IAM role in GCP, not in this
  repo. Nothing here changes who can call the API.
- New endpoints are protected automatically. There is nothing to wire up.
- If this service is ever run **outside** Cloud Run — plain Docker, a VM, or
  `go run` reachable beyond localhost — it has no authentication whatsoever.
  That is the one scenario where app-level auth would need to be added.

Calling the deployed API by hand:

```sh
curl -H "Authorization: Bearer $(gcloud auth print-identity-token)" "$HOST/summary"
```

Identity tokens last one hour, so a stale token shows up as a 403 — refresh it
rather than debugging the app. Note that `gcloud auth print-identity-token` mints
a token whose audience is
the gcloud client ID rather than the service URL; if a *freshly minted* token
still returns 403, pass `--audiences=<service URL>`.

## Published output is public by design

`publishPairings` and `publishSchoolsStatus` in `routes.go` upload to the
`duda_pairings` bucket at the end of every import. Both objects are **publicly
readable with no auth** (verified 2026-08-01). That is intentional: displays and
the public site fetch them directly, and pairings are public information at a
tournament.

So the IAM gate protects *mutations*, not the data. Anything rendered into
`pairings.templ` or `schools.templ` becomes world-readable the moment an import
runs. Do not add anything to those templates that should not be public — judge
emails and student names (as opposed to entry codes) are the obvious hazards, and
both are already present in the database.

Objects are written with `CacheControl: no-store`, and both templates carry
`<meta http-equiv="refresh" content="60">`, so a display picks up a new import
within a minute without cache busting.

Object names are fixed — `pairings.html` and `status.html` — regardless of
tournament id, so only one tournament's output is live at a time. Importing a
second tournament overwrites the first one's published pages.

## Keep the OpenAPI spec in sync

[`docs/openapi.yaml`](./docs/openapi.yaml) (OpenAPI 3.1) describes the HTTP
interface. **Update it in the same change as any change to the interface:**

- a route added, removed, or renamed in `NewServer` (`routes.go`);
- a status code or error body a handler returns — note which `500`s carry a
  `text/plain` message and which are empty, and that an unknown tournament id is
  currently a `500`, not a `404`;
- a JSON field in `domain.go`: its name/tag, its type, or whether it can be
  `null` (a nil slice or pointer encodes as `null`; a slice built with `make` is
  always an array);
- the format of a formatted string (`updateTime`, `startTime`, `date`), or the
  ordering/counting rules a description states.

Describe what the code actually does, not what it ideally should: the spec is
checked against real responses, so an aspirational spec is a wrong one.

Validate after editing:

```sh
npx --yes @redocly/cli@2 lint docs/openapi.yaml
```

It must report the description as valid. Four warnings are expected and
deliberate — no 4xx on `/tournaments` and `/summary` (they have none), a
localhost-only `servers` entry (the deployed URL stays out of this public repo),
and no license. Do not "fix" them by inventing responses or recording the
service URL.

## Adding end-to-end tests

**When you add an endpoint, or new behavior to an existing one, consider whether
the e2e suite should cover it, in the same change.** Usually it should:

- a new read endpoint over imported data: request it in `runScenario`, and add a
  want field to `e2eScenario` and `goldenFile`, so every scenario checks it;
- new behavior in an import or an existing endpoint: add a scenario whose fixture
  triggers it, unless an existing fixture already does;
- writes, parameters, and error responses: a separate `e2e_*_test.go` test, as
  `e2e_start_section_test.go` does.

If you decide against it, say so and why when you report the change.

The e2e suite (`e2e_*_test.go`, root package, `//go:build e2e`) drives the
real `NewServer(cfg)` handler through a full import against fake/containerized
dependencies — no mocks of app code. See [`docs/TESTING.md`](./docs/TESTING.md)
for the full rationale; this section is the quick-reference for adding to it.

Build and run:

```sh
go vet -tags=e2e ./...                              # fast correctness check, no Docker
go test -tags=e2e ./...                              # full suite, needs Docker running
go test -tags=e2e -run TestImportScenarios -v ./...   # iterate on scenarios
```

Plain `go build`/`go test ./...` (no `-tags=e2e`) never touches these files —
that's the point of the build tag, so routine work stays Docker-free.

To add a new scenario:

1. Drop a fixture JSON in `testdata/e2e/` — a `tbapi.TournamentData` payload
   trimmed to whatever `import.go` actually reads (unrecognized/missing JSON
   fields are fine).
2. Add a builder in `e2e_scenarios_test.go` (copy `goldenPathScenario`'s
   shape) returning an `e2eScenario` with the fixture path, tournament
   id/date/name, and the exact expected `TournamentPairings`,
   `TournamentSchoolsStatus`, `TournamentEventSchoolCounts`, and `Summary`
   values, plus the schools, events, tournament list, school results, speaker
   and entry awards (by event id), and student participation.
3. Append `solo(yourNewScenario())` to the `sequences` slice in
   `TestImportScenarios` (`e2e_test.go`).

`runScenario` (`e2e_driver_test.go`) takes `...e2eScenario` and imports each
one, in order, against one shared database, asserting pairings/status/HTML
right after its own import — a plain single-tournament scenario is just a
one-element sequence via the `solo` helper. To test cross-tournament
behavior (a later import overwriting the previously published pages,
`Summary` counting globally rather than per-tournament), add an
`e2eScenarioSequence` builder that composes more than one `e2eScenario` — see
`multipleTournamentsScenario` for the pattern. Only the *last* scenario in a
sequence has its `wantSummary` and `wantParticipation` checked, since both reflect
everything imported so far, not just that one scenario's own tournament.

Full Tabroom exports (`testdata/e2e/duda_*.json`, `dudaSeasonScenario`) keep
their expected values in `testdata/e2e/golden/*.want.json` instead of Go
literals. Regenerate those with `UPDATE_E2E_GOLDENS=1 go test -tags=e2e -run
TestImportScenarios ./...` only after an *intended* behavior change, and
review the diff; never regenerate just to make a failing test pass.

For a new scenario, write no new assertion code — `runScenario` and its `assertDeepEqual` helper
already run every scenario end to end (import → read back pairings/status/
event-school-counts/results/awards/reports/summary JSON → check published GCS HTML); only the expected values change per
scenario or sequence.

Two correctness traps in expected values, both easy to get wrong because
`assertDeepEqual` does a full `reflect.DeepEqual`, not a spot-check:

- **Times are in `America/Chicago`**, not the fixture's timezone —
  `getTimezone()` is hardcoded, and `time.Parse` with no zone in the layout
  reads the fixture's digits as UTC. So a fixture's `"09:00:00"` becomes
  `4:00AM` in the expected value during daylight saving (CDT, UTC-5).
- **`Flighted` is `true` only when a pairing's flight number is `> 1`** — a
  round with a single flight is still `Flighted: false`.

Fake dependencies (`e2e_tabroom_fake_test.go`, `e2e_postgres_test.go`,
`e2e_gcs_test.go`) shouldn't need touching for a new scenario. If a change
there does become necessary, prefer whatever environment variables or flags
the real dependency documents over an undocumented endpoint found by trial
and error — `fake-gcs-server`'s `FAKE_GCS_EXTERNAL_URL`/`FAKE_GCS_PUBLIC_HOST`
env vars (verified via the project's own README and by extracting strings
from its binary) are the reason this suite's GCS setup works at all; an
earlier version of this code used an undocumented internal endpoint instead
and was corrected.

## Git conventions

- **Use [Conventional Commits](https://www.conventionalcommits.org/)** for every
  commit message: `<type>[(scope)][!]: <description>`, e.g.
  `feat(db): add cleanup trigger for schools`. Common types: `feat`, `fix`,
  `docs`, `test`, `refactor`, `chore`, `ci`.
- **`git add` every file you create**, by path, as soon as it is created, so new
  files are not left untracked and missed from a commit. The exceptions are
  scratch files and anything that must never be committed (see "Local
  development"). Staging is not committing: still commit only when asked.
- **No Claude attribution** in commit messages, PR titles, or PR descriptions:
  no "Made with Claude Code" / "Generated with Claude Code" line, link, or
  emoji, and no `Co-Authored-By: Claude` trailer. This overrides any default
  attribution instructions.

## Local development

`.env` supplies config through `godotenv/autoload` (blank-imported in `main.go`),
and is gitignored. Local runs have no auth at all, which is fine against
localhost.

`migrate_db.sh <local|prod> <migrate args...>` reads `LOCAL_DB_URL` /
`PROD_DB_URL`, sourcing `.env` when present and otherwise using the ambient
environment.

This repository is **public**. Never commit `.env`, the compiled `dudosapi`
binary, or any untracked file holding credentials, tokens, or connection strings
— several exist locally and none of them belong in git. Check `git status` before
staging, and prefer `git add <path>` over `git add .`.

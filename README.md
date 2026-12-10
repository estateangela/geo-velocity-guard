# geo-velocity-guard

[![CI](https://github.com/estateangela/geo-velocity-guard/actions/workflows/ci.yml/badge.svg)](https://github.com/estateangela/geo-velocity-guard/actions/workflows/ci.yml)
[![Deploy](https://github.com/estateangela/geo-velocity-guard/actions/workflows/deploy.yml/badge.svg)](https://github.com/estateangela/geo-velocity-guard/actions/workflows/deploy.yml)

A small Go service that flags accounts active from **too many countries in a short window**
(default: 3 distinct countries within 12 hours → move the user to a gray list), plus the
test suite and delivery pipeline I would want around a rule like this in production.

The rule itself is ~50 lines. The interesting part is everything that makes such a rule
*silently wrong* in real systems, and the tests and pipeline that catch it.

## What can go wrong with a rule like this

| Pitfall | What happens | How this repo guards against it |
|---|---|---|
| Client IP taken from the **leftmost** `X-Forwarded-For` entry | Any client can send the header and pin its apparent country, so the rule never fires | `internal/clientip` walks the header from the right and only trusts hops from configured proxy CIDRs; `TestSpoofedForwardedForIsIgnored` |
| Timestamps stored **without a time zone** and read in the wrong zone | Every row shifts by the UTC offset (8h in UTC+8); window boundaries move and decisions flip | Schema uses `timestamptz` only; `TestTimezoneMisreadFlipsDecision` shows the failure mode |
| **Concurrent** requests for the same user | Two transactions both see "not listed yet" and both write a list change | `SELECT … FOR UPDATE` on a per-user row created with `INSERT … ON CONFLICT DO NOTHING`; the concurrency test runs 5× against real Postgres in CI |
| Geo database outage | Lookups fail, every activity has "no country", the rule quietly stops working | Fails open for the user but increments `gvg_geo_lookup_failures_total` and logs a warning, so it can alert |
| Operator clears a user, old activity re-triggers immediately | Same evidence lists the user again seconds later | The window restarts at the last **human** release; releases by `system` don't count |
| Wrong proxy assumption in production | Every request appears to come from the platform's edge IP; all users share one "location" and the rule never fires — with no error anywhere | Found on the first staging deploy: the response echoes the resolved `ip`, and the Fly config reads `Fly-Client-IP` instead of a guessed CIDR list |
| Off-by-one at the window edge | Flaky or wrong decisions around exactly 12h | Table tests at 12h10m (outside), 11h50m (inside), exactly 12h (inside) |

## Architecture

```mermaid
flowchart LR
  C[Client] -->|HTTPS| P[Edge proxy]
  P -->|X-Forwarded-For| API[HTTP API]
  API --> IP[clientip<br/>trusted-proxy aware]
  API --> S[service]
  S --> G[geo resolver]
  S --> R[rule<br/>pure function]
  S -->|tx + row lock| DB[(Postgres)]
  API --> M[/metrics/]
```

- `internal/rule` — the decision as a pure function; no clock, no I/O.
- `internal/service` — one transaction per activity: lock user → read window → evaluate → insert → maybe change list.
- `internal/store` — Postgres implementation and an in-memory one for unit tests and local demos.
- `internal/geo` — `Resolver` interface; a static table ships for the demo, a MaxMind resolver can drop in.

## API

| Method | Path | Notes |
|---|---|---|
| `POST` | `/v1/activities` | `{"user_id","kind"}`; kind ∈ LOGIN, BUY, SELL, WITHDRAW. `simulate_ip` accepted only when `DEMO_SIMULATE_IP=true` |
| `GET` | `/v1/users/{id}/status` | Current list and the last 20 list changes |
| `PUT` | `/v1/users/{id}/list` | Operator action, `Authorization: Bearer $ADMIN_TOKEN`; disabled when the token is unset |
| `GET` | `/healthz`, `/readyz`, `/version`, `/metrics` | Liveness, DB readiness, build version, Prometheus counters |

```bash
curl -X POST localhost:8080/v1/activities -d '{"user_id":"u1","kind":"LOGIN","simulate_ip":"168.95.1.1"}'
curl -X POST localhost:8080/v1/activities -d '{"user_id":"u1","kind":"BUY","simulate_ip":"202.12.27.33"}'
curl -X POST localhost:8080/v1/activities -d '{"user_id":"u1","kind":"WITHDRAW","simulate_ip":"8.8.8.8"}'
# -> "graylisted_now": true
```

## Run locally

```bash
make run            # in-memory store, no dependencies
make up             # Postgres + app via docker compose
make test           # unit tests with the race detector
make test-integration   # needs `docker compose up -d db`
make smoke          # the same smoke test that gates deployments
```

Configuration (env): `PORT`, `DATABASE_URL`, `TRUSTED_PROXIES` (comma-separated CIDRs), `CLIENT_IP_HEADER`
(e.g. `Fly-Client-IP`, `CF-Connecting-IP`; only when the platform edge always overwrites it),
`ADMIN_TOKEN`, `DEMO_SIMULATE_IP`, `RULE_WINDOW` (e.g. `12h`), `RULE_THRESHOLD`.

## Testing strategy

| Layer | Where | Runs |
|---|---|---|
| Rule boundaries (table tests) | `internal/rule` | every PR |
| IP extraction incl. spoofing | `internal/clientip` | every PR |
| Service behaviour, geo failure, release window | `internal/service` (memory store) | every PR |
| HTTP contract and validation | `internal/api` | every PR |
| Row locking and SQL against real Postgres | `*_integration_test.go` | every PR, repeated 5× |
| Container + smoke test | `scripts/smoke.sh` on the compose stack | every PR |
| Smoke test on the deployed version | staging, then production | every deploy |
| Dependency vulnerabilities + staging health | `nightly.yml` | daily, opens an issue on failure |
| Workflow lint + SHA pinning | `ci.yml` → `workflows` | every PR |

## Delivery pipeline

```mermaid
flowchart LR
  PR[Pull request] --> L[lint] & U[unit + coverage] & I[integration<br/>Postgres] & V[govulncheck] & E[e2e<br/>compose + smoke]
  Main[merge to main] --> CI[same CI, reused] --> B[build image once<br/>push to GHCR]
  B --> ST[deploy staging] --> SS[smoke + version check]
  SS --> AP{manual approval}
  AP --> PD[deploy production<br/>same image] --> PS[smoke]
  Main --> RP[release-please<br/>changelog + semver tag] --> T[tag existing image]
```

- **Build once, promote the same image.** Production never gets a fresh build; `/version` is checked after each deploy.
- **Main is never deployed untested.** `deploy.yml` calls `ci.yml` as a reusable workflow.
- **Conventional commits** drive versioning and the changelog via release-please.
- **Dependabot** keeps Go modules, Actions and the base image current.
- **Actions are pinned to commit SHAs** (tags can be moved by whoever controls the upstream repo); a CI job rejects unpinned `uses:` and runs actionlint.

### Enabling deployment (Fly.io)

1. `fly apps create <staging-app>` and `<prod-app>`; make the GHCR package public (or add a registry token).
2. Repo → Settings → Environments: create `staging` and `production`; add yourself as a required reviewer on `production`.
3. Per environment, set variable `FLY_APP` and secret `FLY_API_TOKEN`; set `STAGING_URL` / `PRODUCTION_URL`.
4. Repository variable `DEPLOY_ENABLED=true`. Until then, deploy jobs are skipped and only CI runs.

## Design notes

- **Fail open on geo errors.** Blocking every login because a geo database is down is usually worse than missing a signal for a few minutes, as long as the outage is visible. This is a product decision; flip it in `service.Record` if your threat model differs.
- **Scheduled/system actions are not activities.** A recurring buy executed by a scheduler has no client IP and must not be reported.
- **Region is a country, not a city.** Moving between cities in one country never triggers.

## License

MIT

# Progress

The single source for current project status. Rules for keeping it current are in [`../CLAUDE.md`](../CLAUDE.md). Phase scope and verification tests are in [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md); design in [`ARCHITECTURE.md`](ARCHITECTURE.md); decisions in [`../DECISIONS.md`](../DECISIONS.md).

Last updated: 2026-12-05, from the repository at commit `a9e806a` (Phase 3), clean working tree before this file was updated.

## Repository state (verified from git)

| Item | Value |
|---|---|
| Branch | `main`, tracking `origin/main` |
| Last commit | `a9e806a` "feat: add mock provider with idempotency, rate limit and chaos (phase 3)", on top of `ae13eba` (docs) |
| Working tree | Clean at commit `a9e806a`; this file's own hash update is uncommitted |
| Remote `origin/main` | `git push origin main` succeeded (`ae13eba..a9e806a`) and `git branch -vv` shows `main` level with `origin/main`. GitHub Actions for this push was not looked at |
| Remote | `https://github.com/suleakturk/SmartCampaignComposer.git` |
| GitHub Actions | **Not observed.** It has never been confirmed that CI is green on GitHub; only local `make check` runs |

Commits so far:

| Commit | Content |
|---|---|
| `cf2888d` | Phase 0: skeleton, toolchain, CI (37 files) |
| `912642b` | Phase 1: schema and seed (32 files) |
| `4b036c4` | `docs/PROJECT_CONTEXT.md` |
| `0dfe0d8` | Phase 2: segment, content, audience (28 files) |
| `ae13eba` | `CLAUDE.md` and `docs/PROGRESS.md` |
| `a9e806a` | Phase 3: mock provider (19 files: 9 modified, 10 new) |

## Phase status

| Phase | Status | Commit |
|---|---|---|
| 0. Skeleton and toolchain | Done | `cf2888d` |
| 1. Schema and seed | Done | `912642b` |
| 2. Pure domain logic | Done, approved by the user | `0dfe0d8` |
| 3. Mock provider | Done, reviewed by the user | `a9e806a` |
| 4. Delivery core | **Next, not started** | |
| 5. LLM layer | Not started | |
| 6. Campaign service and API | Not started | |
| 7. End-to-end reliability | Not started | |
| 8. Frontend | Not started | |
| 9. Delivery (README, final decisions, `ai-sessions/`) | Not started | |

## Completed work

### Phase 0: skeleton and toolchain
- Go module `smartcampaigncomposer`; `internal/config` (fail-fast validation, `LLM_PROVIDER` required, no silent mock fallback), `internal/httpserver` (`/healthz`, graceful shutdown); `cmd/api`, `cmd/worker`, `cmd/mockprovider` serve config and `/healthz` only.
- `web/`: Vue app shell with ESLint, vue-tsc, Vitest.
- `Makefile` with Docker fallback, `docker-compose.yml`, `build/` Dockerfiles and nginx config, `.golangci.yml`, GitHub Actions workflow, `scripts/test-inventory.sh`.

### Phase 1: schema and seed
- Goose migrations for `scc` (customer data, campaigns, `llm_calls`, deliveries with snapshot, delete and campaign-freeze triggers, `delivery_attempts`) and `provider` (idempotency records). `internal/store`, `internal/contact`, `internal/seed`, `cmd/migrate`, `cmd/seed`, `internal/testutil/pgtest` (isolated migrated database per test, build tag `integration`).
- Deterministic seed of 5,000 users with deliberately missing and invalid addresses, missing and revoked consents.
- Compose has `migrate` and `seed` one-shot jobs.

### Phase 2: pure domain logic
- `internal/segment`: JSON AST, strict parse, validator with stable issue codes and JSON paths, parameterised SQL compiler (re-validates, takes the reference time as a parameter), deterministic Turkish explanation. Golden SQL files in `internal/segment/testdata`.
- `internal/content`: `{{variable}}` parser, single-pass renderer, GSM-7/UCS-2 measurement, template validation (error versus warning, D-19), exact validation of rendered text, typographic-punctuation warning, URL and coupon checks against the brief (`brief.go`).
- `internal/audience`: one SQL bucket expression shared by `Preview` and `Recipients`; `Classify` is the Go reference used by tests.
- `internal/contact` (changed from Phase 1): `TrimCutset`/`Trim`; `EmailPattern` spells out whitespace instead of `[[:space:]]`, because Go and PostgreSQL disagreed about non-ASCII whitespace (found by the Phase 2 integration tests).
- Design additions recorded in `ARCHITECTURE.md` §4.2, §8, §9 and `DECISIONS.md` D-19.

### Phase 3: mock provider
- `internal/mockprovider`: `payload.go` (strict request parsing, permanent payload rules, canonical JSON and server-side SHA-256), `window.go` (per-channel sliding window, half-open 1 s, release of a slot, per-second admission counts), `chaos.go` (rates as a pure function of seed, key and per-key request number; deterministic rules), `store.go` (insert-or-return in one transaction, lookup, listing, counts), `server.go` (request flow, per-key lock, replay), `admin.go`.
- `cmd/mockprovider` opens the provider database and registers the handlers; `internal/config` gained the mock provider settings (`PROVIDER_DATABASE_URL`, `PROVIDER_ADMIN`, `PROVIDER_RATE_LIMIT`, `PROVIDER_RETRY_AFTER`, `CHAOS_*`, `LATENCY_*`); `.env.example` and `docker-compose.yml` pass them through.
- Design changes recorded in `ARCHITECTURE.md` §3, §4.4 item 5, §4.6, §7.8, §10 and `DECISIONS.md` D-12 (hash computed by the provider only, replay answered before rate limit and chaos, permanent payload rejections recorded, key-based chaos determinism). **Deviation from the earlier text:** the worker no longer sends `X-Payload-Hash` (Phase 4 must not).
- No migration changed; the code matches the existing `provider` migration (it never writes `http_status=422`, which the CHECK still allows).

## Test results

Run on 2026-12-05 against the Phase 3 tree later committed as `a9e806a` (no code changed after these runs; only this file and the commit message were written):

| Command | Result |
|---|---|
| `make check` (vet, golangci-lint v2.15.0, build, `go test -race -count=1 -tags integration ./...` against the compose Postgres, web build and Vitest, compose config, test inventory) | exit 0; golangci-lint **0 issues**; web Vitest 2 of 2 |
| `go test -count=1 -race -tags integration -v ./...` (same database, run through Docker) | 134 top-level tests, 438 subtests, **0 failures, 0 skips** |
| `go test -race -tags integration -count=5 ./internal/mockprovider/` | passed, run after the per-key lock was added (stability check, not a proof of absence of flakes) |
| `go test -count=1 -race ./internal/mockprovider/` (no build tag) | 20 top-level tests, 39 subtests, 0 failures; the 20 integration tests are not part of it |

Per package (top-level / subtests): `audience` 14/23, `config` 12/33, `contact` 3/0, `content` 25/211, `httpserver` 3/2, `mockprovider` 40/39, `seed` 8/0, `segment` 15/67, `store` 14/63. `config` grew by 3 top-level tests (mock provider defaults, overrides, validation); `mockprovider` is new (20 unit + 20 integration tests).

Two checks beyond the suite: deliberately removing the slot release and, separately, the per-key lock made `TestSend_TwoProcessesRaceOnOneKeyAndTheLoserGivesItsSlotBack` and `TestSend_ConcurrentSameKeyAcceptsExactlyOnce` fail, then the code was restored. A manual smoke test built the `mock-provider` image with `docker compose up -d --build mock-provider` and used `curl` for accept, byte-identical replay with `Idempotent-Replay: true`, 422 for a different payload, `/admin/stats`, `/admin/reset`, and 404 on `/admin/stats` with `PROVIDER_ADMIN` unset. That smoke test is not automated.

Go packages **without tests**: `cmd/api`, `cmd/worker`, `cmd/mockprovider`, `cmd/migrate`, `cmd/seed` (wiring only), `migrations` (exercised through `internal/store`), `internal/testutil/pgtest` (test helper). Tests for the `cmd/*` binaries arrive with phases 4 and 6 (`cmd/mockprovider` is wiring; its behaviour is tested through `internal/mockprovider`).

`audience` SQL paths run only with `-tags integration`; plain `go test ./...` does not execute them.

## Open items

Decisions and work that are not done:
- **Whole-campaign rejection on one over-limit recipient** (approval step 4, ARCHITECTURE §6): kept as designed. Skipping and reporting that recipient instead is an open product question (`DECISIONS.md`, open questions).
- Open questions from `DECISIONS.md`: pause/resume and manual re-send, delivery webhooks, background approval job (`approving` state), quiet hours and İYS checks, at-most-once mode for providers without idempotency.
- `README.md` and `ai-sessions/` do not exist (Phase 9). The case requires both; every session export must be scrubbed of keys and personal data.
- `docs/PROJECT_CONTEXT.md` §6 to §8 still say Phase 2 is uncommitted and next. It is a historical hand-over; this file is authoritative for status. It was not rewritten, by instruction.

Not verified:
- GitHub Actions results (see above).
- The real Claude API and the planned `anthropic-sdk-go` integration; nothing calls the API yet and the SDK is not in `go.mod`.
- A full `docker compose up` of every service was not run. Only `mock-provider` (with its `postgres` and `migrate` dependencies) was built and started for the smoke test; `api`, `worker` and `web` were not started in this phase.

## Known technical limitations and debt

Phase 3:
- **Counters, the per-key request numbers and chaos rules live in memory** and vanish on restart or `POST /admin/reset`. Only `idempotency_records` is persistent. After a restart `nth_request_for_key` starts again at 1 for an existing key.
- **Chaos determinism is per key, not global.** For a given seed, key and attempt number the decision is always the same, but the numbering of *concurrent* requests with the same key follows arrival order, delays use the real clock, and window 429s depend on real time. Only the sliding window is tested with a fake clock.
- **The mock provider is a single instance by design, and its rate-limit window is per process.** Two instances with `PROVIDER_RATE_LIMIT=100` would together accept up to 200 requests per second per channel, and `/admin/stats` would not sum them. Compose runs one instance, but nothing enforces it. The 100 messages/second/channel guarantee belongs to the sender (per-channel advisory lock and single pacer, Phase 4, not implemented yet); the provider window only cross-checks it. No test measures multi-instance throughput. Recorded in `ARCHITECTURE.md` §7.8 and `DECISIONS.md` D-12.
- **The per-key lock is in-process.** Across several provider processes only the database arbitrates (tested with two `Server` instances on one database, not with two OS processes). A race loser there briefly occupies a window slot before releasing it, so a concurrent duplicate can still be throttled for an instant when the window is nearly full.
- **Window admissions are counted before chaos** (a request that then gets a chaos 5xx still used a slot, like a real provider would see it). `window_throttled` and `chaos_*` counters are not persistent.
- **Request size and format limits are the mock's own** (64 KiB body, 255-character key, no SMS length check, `to` must match the E.164 or e-mail pattern and not be padded). The real worker (Phase 4) has not been run against them.
- `/admin/messages` returns up to `limit` (default 1,000, max 100,000) accepted records in one response; `/admin/stats` returns a per-key map, which is large for very big runs. Fine for the 2,000-message e2e plan.
- **No real HTTP-level test of `cmd/mockprovider`**: its wiring (pool, config logging) is covered only by the manual smoke test above. `drop_after_accept` is implemented with `panic(http.ErrAbortHandler)`, which the Go server turns into a closed connection; the tests observe the client error, not the TCP-level detail.
- `PROVIDER_ADMIN`, chaos and rate settings are validated, but a value like `PROVIDER_RATE_LIMIT` above 100 is allowed on purpose (the case limit applies to the worker, not to the mock).

Phase 2:
- **Exact per-recipient checks are not wired into any flow yet.** `Render` plus `ValidateRenderedSMS`/`ValidateRenderedEmail` exist, and `TestRecipientsRenderValidate_OnSeedData` runs them on the seed, but that test is not the approval flow. Phase 6 must run the exact check on its own recipients inside the approval transaction.
- Template-level SMS length estimate counts one unit per character of a variable value, adds the longest value of each variable independently, and uses `DefaultMaxValueLen = 30` unless the caller passes real maxima. A value with GSM-7 extension characters is caught only by the exact check. Any GSM-7 template over 70 units gets the "may exceed UCS-2" warning even when no recipient forces UCS-2. Phase 6 should pass real maxima and whether the audience contains UCS-2-forcing values.
- URL check: bare domains are detected only for a fixed list of endings; disguised, variable-built and unlisted-ending domains are not. E-mail addresses are not treated as links and are not checked against the brief.
- Coupon check: lower-case codes, codes split by a space, unlisted marker words and codes over 20 characters are not detected. Listed in `ARCHITECTURE.md` §8 and pinned by "limit:" test cases.
- Zero-width characters (U+200B, U+2060, U+FEFF) are not whitespace: valid inside an e-mail, invalid in a phone number, in both Go and PostgreSQL. Deliberate and tested.
- `audience.Recipients` holds all recipients in memory (fine for thousands, not millions; ARCHITECTURE §6).
- Segment time windows use `now - n days` on `timestamptz`; this assumes a UTC session time zone (the compose database is UTC).
- City validity depends on the caller passing the set of codes from the `cities` table to `segment.Validate`; `segment.Compile` does not check it.

Carried over from earlier phases (full list in `docs/PROJECT_CONTEXT.md` §10): lock-handover timing is designed but not implemented or tested (Phase 4); single DB role, so delete protection on `deliveries` is a trigger and `TRUNCATE` bypasses it; the compose Postgres publishes port 5432 by default (`POSTGRES_HOST_PORT` overrides); `PROVIDER_DATABASE_URL` is now used by the mock provider (Phase 3).

## Next: Phase 4, delivery core

Scope and verification tests are in the Phase 4 row of [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md): `internal/delivery`, `internal/ratelimit`, `internal/dispatch` and `cmd/worker` (claim and lease, pacer at 100/s with burst 1, pre-send and result transactions, retry decision, deadline sweeper, per-channel advisory lock). Design in `ARCHITECTURE.md` §7. It sends `Idempotency-Key` only, with no hash header (see Phase 3).

Do not start it until the user approves Phase 4.

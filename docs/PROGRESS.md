# Progress

The single source for current project status. Rules for keeping it current are in [`../CLAUDE.md`](../CLAUDE.md). Phase scope and verification tests are in [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md); design in [`ARCHITECTURE.md`](ARCHITECTURE.md); decisions in [`../DECISIONS.md`](../DECISIONS.md).

Last updated: 2026-12-05, from the repository at commit `0dfe0d8` (clean working tree at the time, apart from this file and `CLAUDE.md`).

## Repository state (verified from git)

| Item | Value |
|---|---|
| Branch | `main`, tracking `origin/main` |
| Last commit | `0dfe0d8` "feat: add segment, content and audience domain logic (phase 2)", 2026-12-05 |
| Local `origin/main` ref | equals `HEAD` (`0dfe0d8`). The remote was **not fetched**, so this is the last known remote state, not a fresh check |
| Remote | `https://github.com/suleakturk/SmartCampaignComposer.git` |
| GitHub Actions | **Not observed.** It has never been confirmed that CI is green on GitHub; only local `make check` runs |

Commits so far:

| Commit | Content |
|---|---|
| `cf2888d` | Phase 0: skeleton, toolchain, CI (37 files) |
| `912642b` | Phase 1: schema and seed (32 files) |
| `4b036c4` | `docs/PROJECT_CONTEXT.md` |
| `0dfe0d8` | Phase 2: segment, content, audience (28 files) |

## Phase status

| Phase | Status | Commit |
|---|---|---|
| 0. Skeleton and toolchain | Done | `cf2888d` |
| 1. Schema and seed | Done | `912642b` |
| 2. Pure domain logic | Done, approved by the user | `0dfe0d8` |
| 3. Mock provider | **Next, not started** | |
| 4. Delivery core | Not started | |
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

## Test results

Run on 2026-12-05 against `0dfe0d8`:

| Command | Result |
|---|---|
| `go test -count=1 -race -tags integration -v ./...` (Postgres from compose) | 91 top-level tests, 385 subtests, **0 failures, 0 skips** |
| `make check` (lint, build, tests, web, compose config, test inventory) | exit 0; golangci-lint 0 issues; web Vitest 2 of 2 |

Per package (top-level / subtests): `audience` 14/23, `config` 9/19, `contact` 3/0, `content` 25/211, `httpserver` 3/2, `seed` 8/0, `segment` 15/67, `store` 14/63. The Go figures are from the integration run above. The web figure and lint result are from the last `make check` run during Phase 2 review; only documentation files changed after that run, before the commit.

Go packages **without tests**: `cmd/api`, `cmd/worker`, `cmd/mockprovider`, `cmd/migrate`, `cmd/seed` (wiring only), `migrations` (exercised through `internal/store`), `internal/testutil/pgtest` (test helper). Tests for the `cmd/*` binaries arrive with phases 3, 4 and 6.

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
- `docker compose up` after Phase 2 was not re-run; Phase 2 added no service or binary behaviour, but it was not exercised.

## Known technical limitations and debt

Phase 2:
- **Exact per-recipient checks are not wired into any flow yet.** `Render` plus `ValidateRenderedSMS`/`ValidateRenderedEmail` exist, and `TestRecipientsRenderValidate_OnSeedData` runs them on the seed, but that test is not the approval flow. Phase 6 must run the exact check on its own recipients inside the approval transaction.
- Template-level SMS length estimate counts one unit per character of a variable value, adds the longest value of each variable independently, and uses `DefaultMaxValueLen = 30` unless the caller passes real maxima. A value with GSM-7 extension characters is caught only by the exact check. Any GSM-7 template over 70 units gets the "may exceed UCS-2" warning even when no recipient forces UCS-2. Phase 6 should pass real maxima and whether the audience contains UCS-2-forcing values.
- URL check: bare domains are detected only for a fixed list of endings; disguised, variable-built and unlisted-ending domains are not. E-mail addresses are not treated as links and are not checked against the brief.
- Coupon check: lower-case codes, codes split by a space, unlisted marker words and codes over 20 characters are not detected. Listed in `ARCHITECTURE.md` §8 and pinned by "limit:" test cases.
- Zero-width characters (U+200B, U+2060, U+FEFF) are not whitespace: valid inside an e-mail, invalid in a phone number, in both Go and PostgreSQL. Deliberate and tested.
- `audience.Recipients` holds all recipients in memory (fine for thousands, not millions; ARCHITECTURE §6).
- Segment time windows use `now - n days` on `timestamptz`; this assumes a UTC session time zone (the compose database is UTC).
- City validity depends on the caller passing the set of codes from the `cities` table to `segment.Validate`; `segment.Compile` does not check it.

Carried over from earlier phases (full list in `docs/PROJECT_CONTEXT.md` §10): lock-handover timing is designed but not implemented or tested (Phase 4); single DB role, so delete protection on `deliveries` is a trigger and `TRUNCATE` bypasses it; the compose Postgres publishes port 5432 by default (`POSTGRES_HOST_PORT` overrides); `PROVIDER_DATABASE_URL` is unused until Phase 3.

## Next: Phase 3, mock provider

Scope and verification tests are in the Phase 3 row of [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md) and the design in `ARCHITECTURE.md` §7.8 and §10 ("Mock provider"), with D-12. In short: `internal/mockprovider` and the real handlers in `cmd/mockprovider` (`/sms/send`, `/email/send`, admin endpoints), idempotency records written in the same transaction that accepts the message, chaos mode (5xx, 429, delays, accept-then-drop-response), sliding-window rate limit per channel. It builds on the `provider` database migration from Phase 1.

Do not start it until the user approves.

# Project Context — Smart Campaign Composer

> Purpose of this file: hand the project over to a new conversation without losing state.
> It **summarises and points to** the authoritative documents; it does not replace them and introduces no new decisions.
> If anything here disagrees with [`ARCHITECTURE.md`](ARCHITECTURE.md), [`../DECISIONS.md`](../DECISIONS.md) or [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md), those files win.
>
> Snapshot taken: 2026-12-05, after commit `912642b`; status wording refreshed after commit `0dfe0d8`. Phases 0, 1 and 2 are done and committed (Phase 2 in `0dfe0d8`). The next phase is Phase 3.
>
> **Where to look for what:** working rules for Claude Code are in [`../CLAUDE.md`](../CLAUDE.md); the current status (done, test results, open items, technical debt, next phase, last commit) is in [`PROGRESS.md`](PROGRESS.md) and is authoritative over this file. This file stays as the hand-over summary of the case, the stack and the architecture; its §7 and §8 are kept as the record of the state when they were written.

---

## 1. Project purpose

Smart Campaign Composer is the **Insider One — AI Developer Case Study (2026)**. It is an end-to-end system in which a marketer writes a campaign request in natural language, and the system:

1. turns the brief into a **target audience segment** with Claude, validates it in the backend and shows how many people it reaches;
2. generates **SMS and email content** with Claude, streamed to the UI;
3. lets a human **preview, edit and approve**;
4. sends the approved messages through an **asynchronous queue** to a **mock provider**;
5. shows **live delivery status**.

Example brief from the case (in Turkish in the original): send a 30% discount reminder to users in Istanbul who added to cart in the last 30 days but did not buy; friendly but short tone.

**Core case requirements:**
- **Segmentation.** The LLM segment rule is validated in the backend. LLM output is **never executed as SQL**.
- **Consent.** No message goes to a user through a channel they have not consented to.
- **Content limits.** SMS max 160 characters and email subject max 80. Personalisation variables such as `{{first_name}}` are supported.
- **Sending.** Asynchronous queue, **max 100 messages/second per channel**, the same message never sent twice to the same person, and a retry strategy we design ourselves.
- **Tracking.** Live send status, metrics and health check endpoints.
- **AI.** Claude output must be structured JSON and validated in the backend. Tests must run **without a real API key**, using a mock LLM.
- **Resources we build ourselves.** A seed of a few thousand fake users, and a mock SMS/email provider that sometimes returns errors, delays and HTTP 429.
- **Deliverables:**
  - a GitHub/GitLab repository;
  - `docker compose up` single-command setup, including seed and mock provider;
  - `make test`;
  - `README.md` with setup instructions and an architecture summary;
  - `DECISIONS.md`;
  - an `ai-sessions/` folder holding exports of all Claude sessions, with API keys and personal data removed.
- **Bonus (optional).** Scheduled sending, A/B variants, content per user language, CI pipeline.
- **Evaluation weights:** LLM integration 25%, architecture and decisions 20%, backend reliability 20%, frontend 20%, testing and code quality 15%.
- **Deadline.** The case allows 7 days. The exact submission date is not recorded in this repository.

---

## 2. Technology stack

| Area | Choice (version as pinned/installed) |
|---|---|
| Backend language | Go **1.27** (module `smartcampaigncomposer`) |
| DB driver / migrations | `github.com/jackc/pgx/v5` v5.13.0, `github.com/pressly/goose/v3` v3.30.2 (embedded SQL migrations, Postgres session advisory lock) |
| Database and queue | PostgreSQL **17** (`postgres:17-alpine`). The queue is the `deliveries` table, claimed with `FOR UPDATE SKIP LOCKED`. **No Redis** in the MVP. |
| LLM | Claude API. Default model `claude-sonnet-5-5` (`LLM_MODEL`). Planned SDK: `anthropic-sdk-go` (not yet added). |
| Frontend | Vue **3.5**, Pinia 4.1, Vite 8.4, TypeScript 6.0, vue-tsc 3.4, Vitest 5.1 (jsdom), @vue/test-utils, ESLint 10 (flat config with `@vue/eslint-config-typescript`, `eslint-plugin-vue`) |
| Lint | `golangci-lint` **v2.15.0** (config `.golangci.yml`, includes the `integration` build tag), `go vet` |
| Containers | Docker Compose (project name `smartcampaigncomposer`). Go images are built from `golang:1.27-alpine` and run on `alpine:3.22`. Web is built with `node:22-alpine` and served by `nginx:1.29-alpine`. |
| CI | GitHub Actions (`.github/workflows/ci.yml`) using `actions/checkout@v7`, `actions/setup-go@v7`, `actions/setup-node@v7` |
| Toolchain fallback | `make` targets use the local `go`, `golangci-lint` or Node 22 if present. Otherwise they run the same pinned versions in Docker (`golang:1.27`, `golangci/golangci-lint:v2.15.0`, `node:22-alpine`). On the current development machine Go and golangci-lint are **not installed** and the local Node is 20.10, so everything runs through Docker. |

---

## 3. Architecture

Full detail: [`ARCHITECTURE.md`](ARCHITECTURE.md) §2 (components), §4 (data model), §5–7 (state machine, approval, delivery pipeline), §8 (LLM), §10 (API).

| Component | Responsibility | Status |
|---|---|---|
| `web` (Vue SPA behind nginx) | Brief → segment → content → approval → live dashboard. nginx proxies `/api/` to `api`, with SSE-friendly settings. | App shell only |
| `api` (`cmd/api`) | REST API, LLM calls and validation, approval and cancel transactions, SSE streams (content generation and dashboard). Stateless. | Config + `/healthz` only |
| `worker` (`cmd/worker`) | Per-channel dispatchers, each holding a Postgres advisory lock. A pacer rate limiter (100/s, burst 1). Pre-send transaction, retry, lease recovery, deadline sweeper, completion detection. | Config + `/healthz` only |
| `mock-provider` (`cmd/mockprovider`) | `/sms/send`, `/email/send`. Chaos mode (5xx, 429, delays, accept-then-drop-response). `Idempotency-Key` dedup persisted in its own DB, in the same transaction that accepts the message. | `/healthz` only |
| `migrate` (`cmd/migrate`) | One-shot job: applies embedded migrations to the `scc` and `provider` databases. | Done |
| `seed` (`cmd/seed`) | One-shot job: loads a deterministic fake data set (default 5,000 users). Skips when users already exist; `-reset` reloads. | Done |
| `postgres` | Two databases: `scc` (application) and `provider` (mock provider state). | Done |

**Communication:**
- The browser talks to `api` over REST and SSE through nginx.
- `api` calls the LLM provider (`anthropic` or `mock`).
- `api` and `worker` share only the database; there is no direct API↔worker channel.
- `worker` calls `mock-provider` over HTTP with an `Idempotency-Key` header, whose value is the delivery's id (`deliveries.id`).

**Compose start order:** `postgres` (healthy) → `migrate` (completes) → `seed` (completes) → `api`, `worker`. `mock-provider` starts after `migrate`; `web` starts after `api` is healthy.

---

## 4. Finalised technical decisions (summary — see `DECISIONS.md`)

| ID | Decision (one line) |
|---|---|
| D-01 | Backend in Go. |
| D-02 | Queue = PostgreSQL + `SKIP LOCKED`. No Redis in the MVP. |
| D-03 | Segment = JSON AST + our own parameterised SQL compiler. LLM output never becomes SQL text. |
| D-04 | Structured LLM output (tool use + JSON schema), then backend schema and semantic validation, then at most 2 repair rounds, then a human fixes it. Every call is logged in `llm_calls`. |
| D-05 | Two separate LLM calls: segment, then content. |
| D-06 | `LLM_PROVIDER=mock\|anthropic` is required. `anthropic` without `ANTHROPIC_API_KEY` fails at startup; there is no silent fallback to mock. |
| D-07 | SMS must fit one segment: GSM-7 ≤160 units, UCS-2 ≤70 units, measured on the **rendered** content. No national shift tables. |
| D-08 | The approval transaction writes an immutable per-recipient snapshot into `deliveries`. A trigger protects **only** the payload columns; operational columns stay updatable. Approved campaign definitions are frozen. Deleting deliveries is refused by a trigger. |
| D-09 | Consent is checked at preview, at approval and in the pre-send transaction. The pre-send check runs in one transaction guarded by `lease_token`. |
| D-10 | A separate advisory lock per channel (`pg_try_advisory_lock(73501, 1)` for SMS, `(73501, 2)` for email), held on a dedicated connection with a heartbeat. A single pacer per lock owner (`rate.Every(10ms)`, burst 1). |
| D-11 | `MAX_ATTEMPTS_TOTAL=8`, 429s included (DB `CHECK`). `MAX_ERROR_ATTEMPTS=5`. Full-jitter backoff (1s base, 60s cap). `Retry-After` capped at 300s. 30-minute delivery deadline, after which the delivery becomes `failed` / `retry_deadline_exceeded`. |
| D-12 | `deliveries.id` is the `Idempotency-Key`. The mock provider persists its idempotency record in the same transaction that accepts the message, and repeats replay the first result. |
| D-13 | Readiness (`/readyz`) is separate from provider delivery health (`/api/v1/health/delivery`). |
| D-14 | Live updates use SSE. Content generation is a POST, consumed with `fetch` + `ReadableStream`. |
| D-15 | CI is in the MVP and runs real checks. Scheduled sending, A/B variants and per-language content are out of scope. |
| D-16 | Per-channel address buckets: `no_consent` → `missing_address` → `invalid_address` → `eligible`. Deliveries are created only for `eligible`. |
| D-17 | `attempt_count` means **started** attempts (incremented at pre-send commit). It may over-count; it never under-counts (`provider_requests ≤ attempt_count`). |
| D-18 | Cancel: pending, retry-scheduled and leased deliveries become `cancelled`. In-flight requests record their real result but are not retried. Orphaned in-flight deliveries become `cancelled_outcome_unknown`. |

**Other important choices documented in `ARCHITECTURE.md`:**
- **Campaign state machine (§5):** `draft → segment_ready → content_ready → sending → completed | cancelled`.
- **Delivery states (§7.3):** `pending → leased → in_flight → sent | failed | skipped | cancelled`, with `retry_scheduled` in between retries.
- **`final_reason` codes** are lower-case snake_case and enforced by a DB `CHECK` per status: `sent`, `rejected`, `consent_revoked`, `campaign_cancelled`, `cancelled_outcome_unknown`, `attempts_exhausted`, `throttle_exhausted`, `retries_exhausted`, `retry_deadline_exceeded`.
- **NULL trap (§12, "CHECK kısıtlarında NULL tuzağı"):** constraints on nullable columns use `coalesce(<expr>, false)`, because a CHECK passes when its expression is NULL.

---

## 5. Documentation map

| File | Language | Contents |
|---|---|---|
| [`docs/ARCHITECTURE.md`](ARCHITECTURE.md) | Turkish | Architecture **v3**: scope, components, directory layout, configuration table, full data model with SQL, snapshot immutability (§4.5), state machines, approval transaction (§6), delivery pipeline (§7.1 advisory lock, §7.2 pacer, §7.3 claim and `attempt_count` semantics, §7.4 pre-send transaction, §7.5 result transaction, §7.6 cancel, §7.7 retry, §7.7.1 deadline, §7.8 provider idempotency and the ack-loss test flow), LLM layer (§8), SMS encoding (§9), API draft (§10), frontend flow (§11), test strategy and commands (§12). |
| [`DECISIONS.md`](../DECISIONS.md) | Turkish | Decision records D-01…D-19 (context, alternatives, rationale, consequences) and the list of open questions. |
| [`docs/DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md) | Turkish | Phases 0–9 with status, file/responsibility boundaries and the verification tests for each phase, plus the "test coverage honesty" rules. |
| [`CLAUDE.md`](../CLAUDE.md) | English | Instructions Claude Code reads first: working rules, reading order, language and git rules. |
| [`docs/PROGRESS.md`](PROGRESS.md) | English | Current status: completed phases, test results, open items, technical debt, next phase, last commit. Authoritative for status. |
| `docs/PROJECT_CONTEXT.md` | English | This hand-over summary. |
| `README.md` | — | **Does not exist yet** (Phase 9). |
| `ai-sessions/` | — | **Does not exist yet.** The case requires exports of all Claude sessions, with API keys and personal data removed. |

---

## 6. Completed work

### Phase 0 — skeleton and toolchain (commit `cf2888d`)
- **Go config** (`internal/config`): loaders for `api`, `worker` and `mock-provider`.
  - Fail-fast validation that reports all errors together.
  - `LLM_PROVIDER` is required; `anthropic` without a key is an error.
  - Worker bounds: rate 1–100, `MAX_ATTEMPTS_TOTAL` 1–8, lease longer than the send timeout, heartbeat timeout shorter than the interval.
  - The API key is kept out of logs (`slog.LogValuer`).
- **HTTP plumbing** (`internal/httpserver`): `GET /healthz` (liveness) and graceful shutdown.
- **Binaries:** `cmd/api`, `cmd/worker`, `cmd/mockprovider`. Each loads its config and serves `/healthz`; nothing else yet.
- **Frontend** (`web/`): Vue app shell showing the 5 workflow steps, with ESLint, vue-tsc and Vitest set up.
- **Infrastructure:**
  - `Makefile` with the Docker fallback.
  - `docker-compose.yml`.
  - `build/go.Dockerfile`, `build/web.Dockerfile`, `build/nginx/default.conf`, `build/postgres/init.sql` (creates the `provider` DB).
  - `.env.example`, `.golangci.yml`, `.gitignore`, `.dockerignore`.
  - `scripts/test-inventory.sh`.
- **CI:** Go build, vet, golangci-lint and tests; web npm ci, eslint, vue-tsc, vitest and build; compose config validation and image builds; a report of untested packages.
- **Verified locally:**
  - `make check` exit 0.
  - `docker compose up` brought every service up healthy, and `/healthz` returned 200 on all three Go services.
  - The api exits 1 with a clear message when `LLM_PROVIDER` is missing, or when it is `anthropic` without a key.
  - A deliberate `any` confirmed that ESLint really lints the code.

### Phase 1 — schema and seed (commit `912642b`)
- **Migrations** (embedded through `migrations/migrations.go`):
  - `scc/00001_customer_data.sql`: `cities`, `users`, `user_consents`, `events`.
  - `scc/00002_campaigns.sql`: `campaigns` with approval constraints and the `campaigns_freeze_approved` trigger; `llm_calls`.
  - `scc/00003_deliveries.sql`: `deliveries` with every CHECK and the `deliveries_protect_snapshot` and `deliveries_forbid_delete` triggers; `delivery_attempts`.
  - `provider/00001_idempotency_records.sql`.
- **Store** (`internal/store`): `OpenPool`; a `Migrator` (Up, DownAll, Version) using a goose session lock; `schema.go` with `DeliveryPayloadColumns` (13), `DeliveryOperationalColumns` (14), status constants and `final_reason` constants.
- **Contact** (`internal/contact`): `PhonePattern` (E.164) and `EmailPattern`, compatible with both Go RE2 and Postgres POSIX regexes, plus a classifier (`missing_address` / `invalid_address` / `valid`).
- **Seed** (`internal/seed`, `cmd/seed`):
  - Deterministic generation (PCG seed `20261205`; timestamps are offsets from `-anchor`, defaulting to today 00:00 UTC), loaded with COPY in one transaction.
  - The default data set has 5,000 users. Last compose run: 201 missing and 100 invalid emails, 279 missing and 93 invalid phones, SMS consents 3,517 granted / 507 revoked, email consents 3,798 granted / 375 revoked, 815 cart abandoners in the last 30 days, 1,008 first names that force UCS-2.
- **Migrate** (`cmd/migrate`): `-target scc|provider|all`.
- **Test harness** (`internal/testutil/pgtest`, build tag `integration`): every test gets its own freshly migrated database on the server named by `TEST_DATABASE_URL`, and the database is dropped afterwards. If the variable is missing, the tests **fail** rather than skip.
- **Makefile:**
  - `make test` = Go unit + integration tests (`-race`; starts the compose Postgres itself) + web tests.
  - `make go-test` = Go unit tests only.
  - `make test-integration`, `make db-up`.
- **CI:** the Go job runs `make test-integration`.
- **Compose:** `migrate` and `seed` one-shot services were added.
- **Verified locally:**
  - `make check` exit 0.
  - With `-v`: 22 top-level integration and unit tests in `internal/store` and `internal/seed`, 63 subtests, 0 failures, 0 skips.
  - The tests caught a real bug: CHECK constraints let NULL values pass. It was fixed with `coalesce(..., false)` and new negative tests.
  - `docker compose up --build --wait`: `migrate` and `seed` exited 0 and every service was healthy. Re-running the seed left the data untouched.

### Phase 2 — pure domain logic (commit `0dfe0d8`)
- **`internal/segment`:** JSON AST (`and`/`or` groups; `city`, `language`, `cart_add`, `purchase`, `page_view` conditions), strict `Parse`, `Validate` (reports all issues with JSON paths and stable codes), `ValidateProposal` (`unsupported_criteria`), `Compile` to parameterised SQL over alias `u` (takes `Now` as a parameter, re-validates structure, never accepts an invalid AST), deterministic Turkish `Explain`. Schema: ARCHITECTURE §8.
- **`internal/content`:** `{{variable}}` parser (whitelist `first_name`, `last_name`, `city`), `Render` (single pass, values never re-parsed, control characters replaced), GSM-7/UCS-2 `Measure`, template validation with error vs warning severity, exact validation of rendered text. SMS typographic-punctuation warning (`’ “ ” – — …`, NBSP; names each character; only when it is the sole reason for UCS-2). `brief.go`: URL check (scheme/`www` links always, bare domains only for a listed set of endings, e-mail addresses are not links, a host-only brief link allows any path on that host, a brief link with a path allows exactly that path plus query/fragment) and coupon check (explicit "kupon/kod/code: X" after a closed marker list must be in the brief as a whole code = error; letter+digit look-alikes = warning; `100TL`, `50GB`, `A101` are ignored). Limits are listed in ARCHITECTURE §8.
- **`internal/audience`:** the bucket rule as one SQL expression; `Preview` (counts + reachable-any) and `Recipients` (eligible users, trimmed addresses) share it; `Classify` is the Go reference used by tests. `TestRecipientsRenderValidate_OnSeedData` runs Recipients → Render → ValidateRenderedSMS on the seed; it is **not** the Phase 6 approval flow. Phase 6 must run the exact per-recipient check on its own recipients inside the approval transaction.
- **Known estimate limit:** the template-level SMS estimate counts one unit per character of a variable value, so a value with GSM-7 extension characters is only caught by the exact check on rendered text.
- **Zero-width characters** (U+200B, U+2060, U+FEFF) are not whitespace: an e-mail containing one is valid in Go and PostgreSQL, a phone number containing one is invalid in both. Deliberate, pinned by tests.
- **Verified (after the review fixes):** `make check` exit 0 (golangci-lint 0 issues; Go unit + integration with `-race`; web tests 2/2; compose config; image builds). Whole Go module with `-tags integration -race`: 91 top-level tests, 385 subtests, 0 failures, 0 skips. Phase 2 packages: segment 15/67, content 25/211, audience 14/23, contact 3/0 (top-level/sub).

### Packages without their own tests (reported by `make test-inventory`)
- `cmd/api`, `cmd/worker`, `cmd/mockprovider`, `cmd/migrate`, `cmd/seed` contain only wiring. Their behaviour will be tested in phases 3, 4 and 6.
- `migrations` is exercised indirectly by the store integration tests.
- `internal/testutil/pgtest` is a test helper used by every integration test.

---

## 7. Repository state (as observed on 2026-12-05, after Phase 1)

> Historical record of the state when this section was written. For the current state (four commits, last commit `0dfe0d8`) see [`PROGRESS.md`](PROGRESS.md).

| Item | Value |
|---|---|
| Branch | `main` (renamed from an unborn `master` with `git symbolic-ref` before the first commit) |
| Remote | `origin` → `https://github.com/suleakturk/SmartCampaignComposer.git` |
| Upstream | `main` tracks `origin/main`. The local `origin/main` ref points to `912642b`, so the branch was up to date with the last known remote state. The remote was **not** fetched to re-verify. |
| Commits | `cf2888d` chore: bootstrap project skeleton, toolchain and CI (phase 0). `912642b` feat: add database schema and seed infrastructure. |
| Git identity | `user.name` = Şule Aktürk; `user.email` is configured locally (deliberately not copied into this file). The user verified their identity themselves. |
| Working tree | Clean before this file was created. `docs/PROJECT_CONTEXT.md` itself was new and not yet committed at that time (it was committed afterwards as `4b036c4`). |
| GitHub Actions | **Unknown.** Whether CI has run on GitHub after the push, and with what result, has not been checked. |

---

## 8. Phase 2 brief (completed in commit `0dfe0d8`)

> Historical: this was the hand-over brief for Phase 2, which is now done. The next phase is **Phase 3** (mock provider); see [`PROGRESS.md`](PROGRESS.md) and [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md). It must not start until the user approves it. The "Know before starting" notes below were all addressed in Phase 2 (trim equivalence via `contact.TrimCutset`, the real GSM-7 encoder in `internal/content`, the audience integration tests).

**Scope** (from `DEVELOPMENT_PLAN.md`):
- **`internal/segment`:** segment AST types; validator (field whitelist, operator ↔ field type, `within_days` 1–365, city exists in `cities`, depth ≤4, ≤12 conditions, `unsupported_criteria`); compiler to **parameterised** SQL; deterministic human-readable explanation (ARCHITECTURE §4.2, §8; D-03).
- **`internal/content`:** template parser; whitelisted variables `first_name`, `last_name`, `city`; renderer; GSM-7/UCS-2 encoder and unit counter (extension characters count as 2 units, UCS-2 counts UTF-16 code units); content validator (no unresolved `{{…}}`, no URLs or coupon codes absent from the brief, email subject ≤80 runes, worst-case SMS estimate) (ARCHITECTURE §8–9; D-07).
- **`internal/audience`:** per-channel bucket classification (`no_consent` → `missing_address` → `invalid_address` → `eligible`), defined in one place and shared by preview and approval (ARCHITECTURE §4.2; D-16).

**Verification tests** (from the plan): validator table tests; a snapshot of the compiler's SQL output; injection-like strings must stay parameters; GSM-7/UCS-2 unit tables (Turkish letters, extension characters, emoji); bucket counts summing to the matched count.

**Know before starting:**
- Reuse `internal/contact.PhonePattern` / `EmailPattern` and pass them to SQL as parameters.
- `contact.classify` trims with Go `strings.TrimSpace`, which removes any Unicode whitespace. The Phase 1 seed tests compare it with SQL `btrim`, which removes spaces only. The two agree on the seed data because the seed contains no other whitespace, but the audience SQL must use an equivalent trim (or the difference must be handled).
- `internal/seed/stats.go` has an approximate `hasNonGSMBasicTurkish` used only for seed statistics. The real GSM-7 encoder belongs in `internal/content`.
- Audience bucket queries need the Postgres integration harness (`pgtest`, build tag `integration`). Segment and content logic should stay pure, with unit tests.
- Phase 2 must not touch the LLM layer (Phase 5), the API (Phase 6) or the worker (Phase 4).
- **Run commands:** `make test` (needs Docker), `make go-test` (fast, no DB), `make lint`, `make check` (everything CI runs).

---

## 9. Working rules (agreed with the user)

1. Phases go **strictly in order**, as listed in `DEVELOPMENT_PLAN.md`.
2. Each phase touches only the files inside its own boundaries.
3. At the end of each phase, run the tests and checks (`make check`, and `docker compose up` where it is relevant).
4. Report to the user: the commands run, the test results (counts included), the changed and added files, any deviation from the plan, and anything not verified.
5. **Never start the next phase without the user's explicit approval.**
6. **Commits are made by the user.** Do not commit, push or amend on your own initiative. Draft a commit message when asked. (Phase 0's commit was created by the assistant only because the user explicitly said "commit et".)
7. Be honest about test coverage: no empty or placeholder tests, untested packages are listed explicitly, and integration tests fail rather than skip when the DB is not configured.
8. Do not present unfinished work as finished, and do not invent facts. Update `ARCHITECTURE.md`, `DECISIONS.md` and `DEVELOPMENT_PLAN.md` when a phase changes or refines a design point (for example, the Phase 1 switch from `REVOKE DELETE` to a delete trigger).
9. Communicate with the user in Turkish. The existing design documents are in Turkish; this file is in English at the user's request.

---

## 10. Known risks and open items

**Open questions carried over from `DECISIONS.md` (not designed yet):**
- Pause/resume of campaigns, and manual re-send of failed deliveries.
- Delivery webhooks (`delivered` / `bounced`).
- Moving the approval transaction to a background job for large audiences (an `approving` state).
- Quiet hours and regulatory checks (for example İYS).
- An at-most-once mode for real providers without idempotency support.

**Technical risks and unverified items:**
- **GitHub Actions not observed.** CI has never been confirmed green on GitHub; only local `make check` runs have passed.
- **Real Claude API not exercised.** Nothing has called it yet. The model id `claude-sonnet-5-5` and the planned `anthropic-sdk-go` integration are unverified. The LLM layer (Phase 5) does not exist yet.
- **Rate-limit scale.** The guarantee relies on a single dispatcher per channel. Horizontal scaling of dispatch would need a different limiter (D-10).
- **Lock handover.** Takeover safety relies on timing: the heartbeat stops the old owner in about 3s, while Postgres TCP keepalive drops a dead session in about 25s. This is designed but not implemented or tested (Phase 4).
- **Approval scale.** The approval transaction renders and inserts every recipient in a single transaction. That is fine for about 5,000 users but not for millions (documented in ARCHITECTURE §6).
- **Single DB role.** Delete protection on `deliveries` is therefore a trigger; `TRUNCATE` (used by `seed -reset` and tests) bypasses it by design.
- **Trim difference.** Go and SQL whitespace trimming differ (see §8).
- **Port conflict.** The compose Postgres publishes port `5432` by default (`POSTGRES_HOST_PORT` overrides it). A local Postgres on 5432 would conflict.
- **Unused config.** `PROVIDER_DATABASE_URL` is passed to `mock-provider` but not used until Phase 3.
- **Missing deliverables.** `README.md` and `ai-sessions/` do not exist yet. The case requires both, and every session export must be scrubbed of API keys and personal data, including email addresses in commit metadata or transcripts.

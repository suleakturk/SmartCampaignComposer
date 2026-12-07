# Progress

The single source for current project status. Rules for keeping it current are in [`../CLAUDE.md`](../CLAUDE.md). Phase scope and verification tests are in [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md); design in [`ARCHITECTURE.md`](ARCHITECTURE.md); decisions in [`../DECISIONS.md`](../DECISIONS.md).

Last updated: 2026-12-07, after commit `c20f6e7`. **Phase 9 (delivery) is done, verified on a clean copy, committed (`c1863bc`, status recorded in `7d3060c`) and pushed.** All phases 0–9 are complete. Post-Phase-9 commits: `ea1db6c` (monitor fix), `95d5d1a` (cancel race recorded in D-18 and ARCHITECTURE §7.6), `c5b0c5c` (final docs and scrubbed exports), `d759405` (README first paragraph, edited by the developer on GitHub), `a570c84` (mock event window from the brief, Turkish and shorter user-facing messages), `c20f6e7` (UI restyle with a new palette, recent campaigns as a table; see "After Phase 9: UI restyle"), and the commit that contains this update (neutral wording in code comments, test names and docs; the golden file `case_brief.golden` is now `example_brief.golden`).

## Repository state (verified from git)

| Item | Value |
|---|---|
| Branch | `main`, tracking `origin/main` |
| Last commit | The commit that contains this update, directly on top of `c20f6e7` "feat(web): restyle with a new palette; recent campaigns as a table" |
| Working tree | Clean after the commit that contains this update |
| Remote `origin/main` | `origin/main` is at `95d5d1a` (checked with `git fetch` and `git ls-remote origin main` on 2026-12-06; `git rev-list --left-right --count HEAD...origin/main` gave `0 0`): everything up to `95d5d1a` is **pushed**. **The repository is public**: checked without credentials on 2026-12-06, the repository page and `api.github.com/repos/…` answered 200 (`private: false`, `visibility: public`) and `git ls-remote` with the credential helper disabled returned `95d5d1a`. An earlier check the same day had answered 404 for the page and the Actions API; the cause was not found (the visibility read now shows public) |
| Remote | `https://github.com/suleakturk/SmartCampaignComposer.git` |
| GitHub Actions | **Observed on 2026-12-06** through the public GitHub API (repo is now public). Workflow `CI`, jobs: Go (build, vet, lint, unit + integration), Frontend, Docker images and compose config. Run on `1f8b67d`: all three jobs `success`. Runs on the docs-only commits `d62066d` and `8aa1a9a` are also `success`. The runs on the code commits `1b6289e` (Phase 5), `0ad0d60` (Phase 4) and `a9e806a` (Phase 3) show `cancelled`: the workflow has `cancel-in-progress: true` and the follow-up docs commit was pushed right after, so those commits have no completed run of their own; only the following docs commit's green run covers them (same code). Only job and step statuses were read, not the job logs, so test counts and skips in CI are not verified. Phases 0–2 were not looked at. **Phase 6 (`2a1c6c5`): not observed** (the API answered `Not Found` at that time); `2a1c6c5` and `7ab5fc7` have no run read by us. **Phase 7 (`42b6b69`): observed on 2026-12-06** through the public GitHub API, run #14 (id 47643687173, event `push`): `success`; all four jobs `success`: Go (build, vet, lint, unit + integration), Frontend, Docker images and compose config, and the new End-to-end job (steps `make e2e-lint` and `make test-e2e` both `success`, job took ~4 min 43 s). Again only job and step statuses were read, not the logs, so e2e test counts and timings on the runner are not verified. **Phase 8 (`f47b81f`): observed on 2026-12-06** through the public GitHub API, run #16 (id 47649636455, event `push`): `success`; all four jobs `success`: Frontend (lint, typecheck, test, build) 33 s, Go (build, vet, lint, unit + integration) ~3 min, Docker images and compose config ~1 min 46 s, End-to-end ~4 min 19 s. Only job statuses were read, not the logs, so the Vitest count on the runner is not verified. **After Phase 9, observed on 2026-12-06** (public API, no credentials): run #18 on `7d3060c` `success`; #19 on `fc99064` `success`; #20 on `ea1db6c` `cancelled` (superseded by the next push, `cancel-in-progress: true`); **#21 (id 47689890636) on `95d5d1a` `success`, all four jobs `success`** (Go, Frontend, Docker images and compose config, End-to-end). `ea1db6c`'s code is covered by #21's green run (same code). Job logs were not read |

Commits so far:

| Commit | Content |
|---|---|
| `cf2888d` | Phase 0: skeleton, toolchain, CI (37 files) |
| `912642b` | Phase 1: schema and seed (32 files) |
| `4b036c4` | `docs/PROJECT_CONTEXT.md` |
| `0dfe0d8` | Phase 2: segment, content, audience (28 files) |
| `ae13eba` | `CLAUDE.md` and `docs/PROGRESS.md` |
| `a9e806a` | Phase 3: mock provider (19 files: 9 modified, 10 new) |
| `8aa1a9a` | `docs/PROGRESS.md`: Phase 3 commit recorded |
| `0ad0d60` | Phase 4: delivery core, including the review fixes (24 files: 5 modified, 19 new) |
| `d62066d` | `docs/PROGRESS.md`: Phase 4 commit recorded |
| `1b6289e` | Phase 5: LLM layer (19 files: 6 modified, 13 new in `internal/llm`) |
| `1f8b67d` | `docs/PROGRESS.md`: Phase 5 commit recorded |
| `2a1c6c5` | Phase 6: campaign service, API, health and metrics (35 files: 14 modified, 21 new) |
| `7ab5fc7` | `docs/PROGRESS.md`: Phase 6 commit recorded |
| `42b6b69` | Phase 7: end-to-end tests (10 files: 6 modified, 4 new) |
| `5b2779e` | `docs/PROGRESS.md`: Phase 7 commit and CI result recorded |
| `f47b81f` | Phase 8: frontend (43 files: 7 modified, 36 new) |
| `0a63e93` | `docs/PROGRESS.md`: Phase 8 commit and CI result recorded |
| `c1863bc` | Phase 9: README, final decisions, AI session exports, doc fixes (17 files: 6 modified, 11 new) |
| `7d3060c`, `fc99064` | `docs/PROGRESS.md`: Phase 9 commit and push recorded |
| `ea1db6c` | Monitor dashboard follows a campaign change (3 files: `MonitorDashboard.vue`, its spec, `docs/PROGRESS.md`) |
| `95d5d1a` | `DECISIONS.md` D-18 and `ARCHITECTURE.md` §7.6: cancel transaction race (2 files) |
| `c5b0c5c` | Docs after the final review: this file, `README.md` (cancel race limitation), `ai-sessions/README.md`, `.gitignore`; `ai-sessions/scrub_exports.py` and six scrubbed export zips |
| `d759405` | `README.md` first paragraph: case-study label removed (developer, on GitHub) |
| `a570c84` | Mock event window from the brief; Turkish, shorter user-facing messages (27 files, see "After Phase 9: mock window and Turkish messages") |
| `c20f6e7` | UI restyle and recent campaigns table (8 files, see "After Phase 9: UI restyle") |
| (this commit) | Neutral wording in code comments, test names and docs; `ai-sessions/` untouched |

## Phase status

| Phase | Status | Commit |
|---|---|---|
| 0. Skeleton and toolchain | Done | `cf2888d` |
| 1. Schema and seed | Done | `912642b` |
| 2. Pure domain logic | Done, approved by the user | `0dfe0d8` |
| 3. Mock provider | Done, reviewed by the user | `a9e806a` |
| 4. Delivery core | Done, review fixes applied and accepted by the user | `0ad0d60` |
| 5. LLM layer | Done | `1b6289e` |
| 6. Campaign service and API | Done | `2a1c6c5` |
| 7. End-to-end reliability | Done, CI green | `42b6b69` |
| 8. Frontend | Done | `f47b81f` |
| 9. Delivery (README, final decisions, `ai-sessions/`) | Done, verified on a clean copy | `c1863bc` |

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

### Phase 4: delivery core
- `internal/ratelimit`: `clock.go` (`Clock`, `RealClock`, `FakeClock`), `gate.go` (start gate: sliding-window log, at most N admissions in any `StartWindow` = 1 s + 50 ms, takes a deadline, records nothing on cancel or expiry), `pacer.go` (own GCRA-like pacer, burst 1; a 429 halves the rate down to `min(10, max)`, +10/s every 5 s from the last change; a rate change reschedules from the last start, so no burst after a 429). No new dependency (`golang.org/x/time/rate` was not added).
- `internal/delivery`: `policy.go` (response and error classification, `Decide` retry decision, full-jitter backoff, `Retry-After` parsing and clamping); `queue.go` (claim with the §7.3 CTE, claim and pre-send take a `DB` (the dispatcher passes the lock session), result transaction fenced by `lease_token`, `ReleaseAfterFailedPreSend` (immediate release after a pre-send error), `ReleaseLeases` by token, deadline sweeper, campaign finisher with `cancelled_outcome_unknown`, `CancelCampaign` for Phase 6, queue depth). `reservation.go`: single-use `Reservation` returned by pre-send; `Start` and `Undo` settle it once (atomic CAS); `Undo` locks the row by lease token, checks the campaign status, deletes exactly the open attempt record (otherwise rolls back) and sets `cancelled/campaign_cancelled` for a cancelled campaign, else `pending`/`retry_scheduled`. `deliverytest/fixtures.go`: integration fixtures.
- `internal/dispatch`: `lock.go` (per-channel session advisory lock on a dedicated connection, `application_name` with the worker id, heartbeat via `pg_locks`; a one-slot semaphore serialises heartbeat and transactions on that connection, and a busy tick is skipped, not counted as a loss), `provider.go` (`prepare` builds the request before the gate, `do` sends it; HTTP client: `Idempotency-Key` only, no hash header, `GetBody = nil` so net/http never re-sends silently), `dispatcher.go` (lock loop, handover grace; claim → semaphore → pre-send on the lock session → pacer → prepare → start gate with the reservation deadline → `Start` → HTTP; started requests always finish and are recorded; an unstarted reservation is undone on shutdown, lock loss, cancellation or expiry), `maintenance.go` (deadline sweeper every 10 s, campaign finisher every 5 s).
- `cmd/worker`: SMS and e-mail dispatchers, maintenance loop, `/healthz`, structured `slog`, graceful shutdown. Worker id = hostname + 4 random bytes.
- Design changes recorded in `ARCHITECTURE.md` §7.1, §7.2, §7.3, §7.4, §7.6, §7.7 and "Sağlık ve metrikler", and in `DECISIONS.md` D-09, D-10, D-17, D-18:
  - own pacer; order pre-send → token (consent window grows from microseconds to at most one pacer interval);
  - heartbeat checks `pg_locks` instead of `SELECT 1`;
  - **handover grace** (heartbeat interval + timeout + 1 s, 4 s by default) before a new owner's first request, because a server-side session termination frees the lock immediately while the old owner is still running;
  - a reservation whose request never started (shutdown, lock loss, expiry) is taken back instead of the earlier "expire the lease and count it as ambiguous";
  - **review fixes (same phase):** start gate as the hard cap right before the HTTP start (D-10, §7.2); claim and pre-send on the lock session, so a pre-send cannot commit after the lock is lost (B1 fence, D-10, §7.1); `ReservationTTL` = 2 × `StartWindow` and handover grace = max(heartbeat interval + timeout, `ReservationTTL`) + 1 s, so the grace no longer depends on the old worker's heartbeat settings; single-use reservation and campaign-aware undo (D-17, D-18, §7.3, §7.4);
  - cancelled campaign + ambiguous result → `cancelled_outcome_unknown`; a permanent rejection stays `failed/rejected` even after cancellation.
- Deferred to Phase 6 by the user's decision: worker `/readyz`, `/metrics`, `/api/v1/health/delivery`.
- No migration changed.

### Phase 5: LLM layer
- `internal/llm`: `types.go` (`Provider`, request and proposal types, `Usage`/`Attempt`, `ContentDelta`, errors), `backend.go` (`Backend`, `Turn`, `Tool`, `Exchange`), `engine.go` (`Engine`: strict parse, `segment.ValidateProposal`, `content.ValidateSMS/ValidateEmail`, repair loop, per-call timeout), `prompt.go` (system prompts, tool schemas; the brief is passed inside `<brief>` as data).
- `internal/llm/mock`: deterministic fixtures from the brief, or an injected `Scenario`; goes through the same `Engine`. `internal/llm/anthropic`: `anthropic-sdk-go v1.84.0`, forced single tool, segment call non-streaming, content call streaming, SDK retries off. `internal/llm/factory`: picks the provider from `config.LLM` (no silent mock fallback, D-06).
- New dependency `github.com/anthropics/anthropic-sdk-go v1.84.0` (plus its indirect modules in `go.mod`/`go.sum`).
- Design recorded in `DECISIONS.md` D-20 and `ARCHITECTURE.md` §8. **Deviations from the approved plan:** (1) the repair loop sits in an `Engine` over a `Backend` interface instead of inside each provider; (2) the `Provider` interface additionally returns `Usage.Attempts`, which Phase 6 turns into `llm_calls` rows; (3) a `SegmentRequest.Cities` field carries the valid city codes (as planned) and issue paths sent to the model are rewritten from `$...` to `$.segment...`.
- Nothing is wired into `cmd/api` yet (Phase 6). No migration changed, no config field added.

### Phase 6: campaign service and API
- `internal/campaign`: `Service` (create, get, list; segment generation, manual segment edit with version check; audience preview with samples; content generation with streaming, manual content edit, preview with per-channel encoding/units/violation statistics; `Approve`, `Cancel`; `Stats`, `Deliveries`, `Attempts`). Every model call becomes `llm_calls` rows from `Usage.Attempts` (one per attempt).
- **Approval** (`approve.go`, ARCHITECTURE §6): `REPEATABLE READ`, retry on SQLSTATE 40001, campaign row `FOR UPDATE`, idempotent replay for the same versions, exact per-recipient `Render` + `ValidateRenderedSMS/Email` on the recipients selected inside the transaction, batch insert into `deliveries` (unnest, chunks of 1000), campaign set to `sending`. One violating recipient rejects the whole campaign (`422 VALIDATION_FAILED` with count and samples).
- `internal/httpapi`: the §10 endpoints on `net/http` `ServeMux` patterns, SSE for content generation (`delta`, `repair`, `validation`, `done`, `error`) and for `GET /campaigns/{id}/stream` (`stats` every interval, then one `end`). Error body `{"error":{"code","message","details"}}`; a 500 is opaque (`iç sunucu hatası`, details only in the log).
- `internal/health`: `/readyz` checks (database, migrations current, LLM config; never the provider, D-13), `LoopsCheck` for the worker, `/api/v1/health/delivery` (`healthy|degraded|down|unknown`, lock owner from `pg_locks`), Prometheus `Metrics` (a database collector for `scc_deliveries_total` and `scc_queue_depth`, hooks for the rest).
- `internal/dispatch`: new `Observer` interface (`Tick`, `LockHeld`, `LimiterRate`, `Attempt`, `RetryAfterClamped`; no-op by default) and `LockOwner`. `cmd/worker` now serves `/readyz` and `/metrics`; `cmd/api` serves everything above. This closes the Phase 4 deferral.
- `internal/store/version.go` (`LatestVersion`, `AppliedVersion`), `config.API.DeliveryDeadline` (`DELIVERY_DEADLINE`, default 30m), `docker-compose.yml` passes the LLM and deadline settings to `api`.
- New dependency `github.com/prometheus/client_golang v1.25.0`. No migration changed.
- Design in `DECISIONS.md` D-21 and `ARCHITECTURE.md` §10 and the health section.
- **Requirement for Phase 9 (user, 2026-12-06): the README must state clearly that the API is for demonstration, has no authentication, and is not designed for real user data or real message sending.** The API deliberately has no authentication (case-study scope).
- Deviations from the approved plan: none in scope. Worth knowing: a bug found by the new tests was fixed in the same phase (`LockOwner` read `pg_locks` for the whole cluster instead of the current database; `AppliedVersion` failed on a database without the goose table).

### Phase 7: end-to-end reliability
- `tests/e2e` (build tags `integration` and `e2e`): `TestMain` builds `cmd/api`, `cmd/worker` and `cmd/mockprovider` with `-race`; every test opens its own `scc` and `provider` databases (`pgtest`) and starts the binaries as operating-system processes on free ports with an explicit environment (nothing inherited). A process that exits non-zero after SIGTERM or prints a data race report fails the test. Campaigns are built through the HTTP API (create, save segment and content by hand, approve; `LLM_PROVIDER=mock`, the model is not called). Customers are inserted with SQL (city `testkent`, valid addresses, both consents).
  - `harness_test.go`: build, process start/stop/SIGKILL, stack (provider, API, workers), API and provider admin helpers, `checkNoDuplicates` (per delivery: provider requests ≤ `attempt_count`, ≤ 1 acceptance, `provider_message_id` matches; across the provider: one record per key, ≤ 1 acceptance per channel and recipient, no key outside the campaign, acceptances = sent), `checkPerSecond` (provider's per-calendar-second admissions and a sliding 1 s window over acceptance times).
  - `ack_loss_test.go`: timed-out acceptance replayed (§7.8 steps 1–4); worker process killed with SIGKILL while its accepted request is open, second worker finishes with `lease_expired` + `replayed`; 20 concurrent requests with one key against the provider binary.
  - `bulk_test.go`: 2,000 deliveries, two workers, chaos 10 % drop-after-accept, 5 % 5xx, 5 % 429.
  - `rate_test.go`: 3,000 deliveries against a provider limit of 1,000 (measures the sender), and 2,000 against a provider limit of exactly 100 (correctness only).
- `Makefile`: new `e2e-lint` (go vet + golangci-lint with both tags on `./tests/e2e/...`) and `test-e2e` (`-race -count=1 -timeout 20m -v`, starts the compose Postgres). Existing targets are unchanged; `make check` does not run e2e.
- `.github/workflows/ci.yml`: new `e2e` job (`make e2e-lint`, `make test-e2e`). Existing jobs unchanged.
- Docs: `ARCHITECTURE.md` §2 (directory), §7.8 (100/s note, test environment, variant A rewritten, variants B, bulk and new item 8 for the rate check), §12 (E2E row, commands, CI); `DECISIONS.md` D-12 verification line (file names, SIGKILL); `DEVELOPMENT_PLAN.md` Phase 7 row and the coverage note. No new decision.
- **Contradictions found and resolved in the docs (no code change):** (1) §7.8 variant A said cancelling the worker's context simulates a crash; since Phase 4 (D-17, D-18) a cancelled worker finishes and records started requests, so the test kills the real process instead. (2) Checking "≤100 per second at the provider" with `PROVIDER_RATE_LIMIT=100` proves nothing, because the provider then enforces it itself; the sender check uses a provider limit of 1,000. (3) §7.8 still said the sender guarantee was "to be implemented in Phase 4". (4) The directory overview said e2e runs "on compose"; it runs the binaries against compose Postgres, not the compose stack.
- **No product bug was found.** No Go code outside `tests/e2e` changed.

### Phase 8: frontend
- `web/src/api`: `types.ts` (TypeScript mirrors of the Go JSON), `client.ts` (`fetch` client, `ApiError` with the stable code, status and details; `NETWORK` for an unreachable server or a non-API body), `sse.ts` (SSE parser for `fetch` + `ReadableStream`, used by both streams, D-14).
- `web/src/lib`: `smsUnits.ts` (indicative copy of `content.Measure` plus a template worst-case estimate, D-22), `partialJson.ts` (string fields of an unfinished tool-input JSON, display only), `labels.ts` (Turkish labels for statuses, buckets, reasons, error codes), `approval.ts` (preview vs. approval bucket difference, violation details), `stats.ts` (failure rows, deadline part, finished summary line), `hash.ts` (location hash access; see the type note below).
- `web/src/stores`: `campaign` (open campaign, segment, audience, content, preview, approve, cancel; `VERSION_MISMATCH` reloads the campaign), `contentStream` (generation SSE: `delta`/`repair`/`validation`/`done`/`error`, stop), `monitor` (stats SSE with reconnect 1/2/5/10 s, none after `end` or 404; delivery health polled every 5 s).
- `web/src/components`: `BriefForm`, `SegmentStep` (generate, unsupported criteria, issues, JSON editor), `BucketTable`, `ContentStep` (live stream, repair notes, hand edit), `SmsCounter`, `ApproveStep` (sample, audience statistics, confirmation dialog, result and difference, rejection details), `MonitorDashboard` (counters, throughput, health and lock owner, cancel), `FailureBreakdown` (deadline card apart, never attempted, ambiguous cancellations, opens the filtered list), `DeliveryList` (keyset paging, attempt history), `ErrorBanner`, `IssueList`.
- `App.vue` and `workflow.ts`: step navigation and the `#/campaigns/<id>/<step>` route; steps open according to the campaign state. No new dependency (`package.json` unchanged).
- Docs: `DECISIONS.md` D-22 (and the missing index rows for D-20 and D-21), `ARCHITECTURE.md` §2 (directory), §7.7.1, §11 (Phase 8 status), §12 (frontend row), `DEVELOPMENT_PLAN.md` Phase 8 row and coverage note.
- **Contradiction found and resolved in the docs (no code change):** ARCHITECTURE §7.7.1 said `stats` returns the `failed` breakdown per channel; the API returns it for the whole campaign. The UI shows it campaign-wide (user's choice C), the text was corrected.
- **Bug found and fixed in the same phase:** after "create campaign" the brief form was unmounted as soon as the store held the new campaign, so its `open` event was lost and the page stayed on the brief step. Creation moved to `App.vue`; caught by the new `App.spec.ts` test, not by hand.
- **Type note:** `web/tsconfig.vitest.json` (outside the Phase 8 boundary) has `"lib": []` and only Node types, so `window` and DOM element types do not type-check in files it covers (all of `src`). `lib/hash.ts` reaches the location through a small typed wrapper and tests cast elements instead of touching the config.
- Go code, migrations, `build/`, `Makefile`, CI and `web/package.json` are unchanged.

### Phase 9: delivery
- `README.md` (English, at the user's request before commit; first written in Turkish): demo warning (no authentication, not for real user data or real message sending; Phase 6 requirement), one-command setup and ports, usage walk-through, chaos settings, configuration, architecture summary, requirement → solution table with decision ids, test commands, limitations and what is not verified (real Claude API above all), document map.
- `DECISIONS.md`: final-status note; the superseded statements in D-10 (`rate.Every(10ms)`, heartbeat `SELECT 1`) are marked in place and pointed at the Phase 4 changes; new section "Doğrulanmamış varsayımlar" (real Claude API, provider-side ≤100/s, lock handover under a frozen process, SSE behind a proxy, scale). No decision changed, no new decision.
- `ai-sessions/`: `export_sessions.py` converts the Claude Code transcripts (`~/.claude/projects/<project>/*.jsonl` and the one subagent transcript) into Markdown in their original order: user prompts, assistant text, tool calls with their full input and tool results (results cut at 2,500 characters; inputs were first cut at 3,000 and are now kept whole after the fidelity check), compaction summaries and notifications. Dropped: system prompts, harness attachments (environment, account and organisation ids, `<system-reminder>` blocks) and thinking blocks (stored only as encrypted signatures with empty text). Scrubbed: the developer's name, GitHub login and local user name (terms passed on the command line, never written to the repo), every e-mail outside a fixture allow-list (two real addresses found), key and token shapes (no real key found; the fake `sk-ant-secret-value` from `internal/config` tests is kept on purpose), claude.ai artifact share links (the case document link). `--check` rescans the output. Seven sessions (01–07), plus `ai-sessions/README.md` and `INDEX.generated.md`. No session was invented or completed; session 07 (this one) ends at the moment of export.
- Small doc fixes approved by the user: `CLAUDE.md` stack line (SDK added in Phase 5), `docs/ARCHITECTURE.md` status line, §2 diagram (claim and pre-send on the lock session, start gate) and directory list (`ratelimit`, `dispatch`), this file's stale Phase 3 note.
- Pre-commit fixes requested by the user after the Phase 9 report: README translated to English; export script keeps tool inputs whole; session 07 re-exported after the Phase 9 report; developer's name removed from `docs/PROJECT_CONTEXT.md`; export fidelity checked against the raw transcripts (per session, the counts of user messages, assistant text blocks, tool calls and tool results match) and the format compared with the case's `/export` requirement (documented in `ai-sessions/README.md`). These changes touch documents and the export script only; the clean-copy verification below was not rerun for them.
- No Go, TypeScript, migration, compose, Makefile or CI change.

### After Phase 9: monitor fix (2026-12-06, committed as `ea1db6c`, pushed)
- **Bug found in a full `docker compose up --build` check of a clean clone:** when the route changed straight from one campaign's monitor to another's (a pasted link, back/forward), the header showed the new campaign but the dashboard kept the previous campaign's stream and counters. `MonitorDashboard.vue` started the stream once in `onMounted`; the component stays mounted on such a route change. Opening a campaign from the list was not affected. No backend effect.
- Fix: `web/src/components/MonitorDashboard.vue` follows the campaign id with a `watch` (`immediate`) and restarts the stream, closing the delivery list and the cancel confirmation. New test `MonitorDashboard.spec.ts` "follows a switch to another campaign while it stays mounted"; it fails against the previous component (checked) and passes with the fix.
- Verified with `make web-lint`, `make web-test` (Vitest 13 files, **105 tests**, 0 failures), `make web-build`. Browser check on the full compose stack built from the working tree (`docker compose -p sccaudit up --build`, built-in browser, mock model): after a full page load of the new bundle, a hash-only switch from campaign A's monitor (2,172 sent, two channels) to campaign B's (390 sent, SMS only) showed B's numbers, and back showed A's again, with no page reload and no console errors. No Go code changed.

### After Phase 9: cancel transaction race, real exports (2026-12-06)
- **Cancel race recorded (`95d5d1a`, documentation only, no code change).** In a full `docker compose` stack (mock model, chaos off) a 6,317-delivery campaign was cancelled about 2.3 s after approval: 6,145 rows `cancelled/campaign_cancelled`, 172 `sent`; 36 of those messages have `sent_at` after `cancelled_at` (29 SMS, 7 e-mail), the latest pre-send 304 ms after the cancel transaction began. No duplicate send, consent violation or inconsistent row. Cause (inferred from the code, the cancel transaction's duration was not measured): under `READ COMMITTED`, pre-sends that commit while the cancel transaction is still running move an untouched `leased` row to `in_flight`, and the cancel's `UPDATE` then skips it. Decision unchanged: such rows count as in-flight requests; "no new send after cancel" holds from the cancel's **commit**. A possible fix (`FOR SHARE OF c` in pre-send) was **not implemented and not tested**. Text: `DECISIONS.md` D-18, `ARCHITECTURE.md` §7.6; summarised in `README.md` "Limitations".
- **Real Claude exports.** `ai-sessions/exports/` holds six zips (sessions 01–06) taken with the desktop app's session menu Export and scrubbed by the new `ai-sessions/scrub_exports.py`: the same name, order and JSON structure as the raw export; personal data, e-mail addresses, key shapes, share links, organisation and account ids replaced. Checked on 2026-12-06: `scrub_exports.py --check` → 6 zips, 36 text entries, OK; `export_sessions.py --check` (Markdown) → OK; a separate scan of every zip entry and `metadata.json` for the developer's name, login, local user name and mail fragments found none; the three screenshots in session 06 carry no EXIF data and show only the demo app. **By the developer's decision (2026-12-06) the Phase 9 session (07) is not exported as a zip**; it is present only as the Markdown dump, which ends before the post-Phase-9 work (monitor fix, D-18 record, export scrubbing, this documentation pass).
- `.gitignore` now excludes `.export-tmp/` and `session-export-*.zip`, so an unscrubbed export cannot be added by accident. No `.export-tmp/` exists on this machine and none was ever committed.

### After Phase 9: mock window and Turkish messages (2026-12-07)
- **Mock event window.** With `LLM_PROVIDER=mock` (the compose default) a brief saying "son 5 günde" produced `within_days: 30`: the mock fixture always wrote 30. `internal/llm/mock/mock.go` now reads the first explicit "N gün" in the brief, clamps it to 1–365 and keeps 30 when there is none; it does not interpret phrases such as "geçen hafta". New test `TestSegmentFixture_WindowFromBrief` (7 cases). README's mock paragraph says so. The real Claude backend is unchanged and was not called.
- **User-facing messages in Turkish.** Messages that reach the UI were English: content and segment validation, campaign errors (state, version, approval, empty audience, LLM), API errors (`internal error` → `iç sunucu hatası`, also in ARCHITECTURE §10). They are now Turkish; stable codes are unchanged. SMS and e-mail length messages were shortened at the user's request, for example "En uzun isimle 172 karaktere çıkıyor, sınır 160. Lütfen mesajınızı kısaltın."; they no longer name GSM-7/UCS-2 or "birim". The typographic warning names the characters and their replacements instead of `U+XXXX`.
- **UI.** `IssueList.vue` shows "Hata!"/"Uyarı!", a Turkish field label (`FIELD_LABELS`) and the message; the code is only in `data-code`. `ErrorBanner.vue` no longer shows the code, and for `VALIDATION_FAILED` only the hint (the issues are listed beside it). An approval rejected for recipients (`RECIPIENT_LIMIT_EXCEEDED`) is one sentence with the count, no per-recipient list; it says "karakter sınırını aşıyor" only when every sample is a `*_too_long` code.
- **Not changed, known:** Go's own JSON decoder text after "geçerli JSON değil: "; mock provider error messages (it imitates an external provider); campaign status values appear as codes in some messages (`kampanya durumu "sending"`); LLM prompts stay English, so the repair loop now feeds Turkish issue messages to the model (not tried with the real API). "Karakter" in the length messages counts SMS units, so `{ } [ ] € ~` count 2. The editor's SMS counter (GSM-7 badge, 30-character assumption) is unchanged.
- **Verified (2026-12-07):** `make lint` 0 issues; Go `-tags integration -race` all packages `ok` (after the last message edits only `content`, `llm/...`, `campaign/...`, `httpapi` were rerun, all `ok`); one non-race `-json` run counted 306 top-level tests and 593 subtests with one failure in the timing test `TestDispatch_TwoChannelsAtOnceKeepSeparateLimits` (e-mail took 5.0 s, want ~3.1 s), which passed in the `-race` run and in three isolated reruns; `make web-test` 13 files, **106 tests**, 0 failures. Browser check on the rebuilt compose stack (built-in browser, mock model): "son 5 günde" → rule with 5 days; no number → 30 days; over-long SMS, UCS-2 risk and typographic warnings show the new texts; an approval with 30 UCS-2 violations is rejected with the one-sentence notice and nothing is queued. Two test campaigns ("Doğrulama 5 gün", "Doğrulama SMS") were left in the local database. CI for this commit: not observed.

### After Phase 9: UI restyle (2026-12-07)
- **New palette:** dark top bar (`#18181b`), cream surface (`#f6f3ee`/`#efebe4`), plum ink (`#261a28`), orange-red accent and gradient (`#ff6126 → #e92e2f`) for primary buttons, the active step, focus rings and the progress bar. Font Figtree, self-hosted through the new dependency `@fontsource-variable/figtree` (no request to a font CDN). All of it is in the global style block of `web/src/App.vue`; the header moved into a full-width top bar.
- **Status badges** have one colour per campaign status (`status--<status>`) in the campaign header, the recent list and the monitor.
- **Recent campaigns** (`BriefForm.vue`) is a table: name with a one-line brief, status badge, channel chips, creation time (`tr-TR`), "Aç →"; the whole row opens the campaign; brief and date columns hide below 640 px. New test in `App.spec.ts` (columns, badge, channels, row click opens the campaign).
- **Verified (2026-12-07):** `make web-test` 13 files, **107 tests**, 0 failures; `make web-lint` clean; `make web-build` OK. Brief, approve, content and monitor screens looked at in the built-in browser on the rebuilt compose stack (desktop width only; the narrow layout was not checked). No Go change. CI for this commit: not observed.

## Test results

Run twice on 2026-12-06 after `95d5d1a` (local working tree with the final documentation edits, Docker toolchain); the second run, just before the final commit, is shown (the first gave the same counts, e2e 217 s):

| Command | Result |
|---|---|
| `make test` | **exit 0**; 19 Go packages `ok`, 9 packages without test files (`migrations`, `pgtest`, `deliverytest`, `campaigntest`, `cmd/api`, `cmd/worker`, `cmd/seed`, `cmd/mockprovider`, `cmd/migrate`); no `SKIP`, no data race reported; Vitest **13 files, 105 tests passed** |
| `make test-e2e` | **exit 0**; 6 tests passed (`TestAckLoss_…`, `TestWorkerCrash_…`, `TestConcurrentSameKey_…`, `TestBulkChaos_…`, `TestRate_AtMost100PerSecond…`, `TestRate_AgainstAProviderLimitOfExactly100…`), no skips; `ok … 207.894s` |

Not run in this re-run: `make check` (lint, build, compose config), the CI workflow on GitHub, the real Claude API. The cancel race described above is not covered by any automated test.

### Phase 9 test results (historical)

Phase 9 verification on 2026-12-06. The clean copy was made from exactly the files git tracks or would track (`git ls-files -co --exclude-standard`, so no `.env`, no `node_modules`) in a scratch directory. Before it, the compose volume `smartcampaigncomposer_pgdata` and the tool caches `scc-gomod`, `scc-gobuild`, `scc-golangci`, `scc-web-node-modules` were deleted (user approved), and the images were rebuilt with `--no-cache`. Local Go and golangci-lint are absent and local Node is 20, so every `make` target ran in Docker (`make toolchain`).

| Command (in the clean copy) | Result |
|---|---|
| `docker compose build --no-cache` then `docker compose up -d` | exit 0 (build 2 min 33 s, start 13 s); `migrate` applied 3 `scc` + 1 `provider` migrations; `seed` loaded 5,000 users (815 cart abandoners in 30 days); `api`, `worker`, `mock-provider` healthy |
| `curl` health endpoints | api `/readyz` 200 (database, migrations, llm_config ok); worker `/readyz` 200 (database, dispatchers ok); mock-provider `/healthz` 200; `/api/v1/info` through nginx (`:3000`) 200 with `auth: none`, `demo: true`, `llm_provider: mock`; `/api/v1/health/delivery` 200 (`unknown`, lock owner shown on both channels) |
| Browser smoke test at `http://localhost:3000` (built-in browser, mock model, chaos off) | created a campaign with the README's example brief; segment: 270 matched, e-mail 190/71/8/1, SMS 180/76/11/3; content streamed over SSE through nginx (version 1, GSM-7 32/160); preview 0 violations, SMS GSM-7/UCS-2 150/30; approval dialog → "370 mesaj kuyruğa alındı"; dashboard "370 gönderildi · 0 başarısız", stream ended, both channels "Sağlıklı", lock owner shown. API `/metrics` then showed `scc_deliveries_total` sent 190 e-mail + 180 SMS |
| `make test` | **exit 0**, 4 min 7 s; 19 Go packages ok, 9 without test files; **Vitest 13 files, 104 tests passed** |
| `make check` | **exit 0**, 7 min 34 s; golangci-lint **0 issues**; build ok; same Go and Vitest results; compose config ok; test inventory lists the same 9 packages without tests |
| `go test -race -count=1 -tags integration -json ./...` (same container setup as `make test-integration`, counted from the JSON events) | **305 top-level tests, 586 subtests, 0 failures, 0 skips** (same as Phase 6; no Go code changed since) |
| `python3 -I ai-sessions/export_sessions.py --check --out ai-sessions --redact …` | `check: OK` (no e-mail outside the allow-list, no key shape, no share link, none of the redacted terms) |

What Phase 9 verification does **not** prove: `make test-e2e` was not rerun at that time (it was rerun later the same day, see above); the Docker *base* images (`golang`, `node`, `nginx`, `postgres`, `alpine`) were already pulled, so a first pull on a new machine was not timed; the clean copy is not a `git clone` of a pushed commit (the Phase 9 files are uncommitted), so GitHub Actions has not run on it; the real Claude API was not used (user's instruction); the smoke test did not try chaos, cancellation, reconnects or a slow model; the export script has no automated test, its output was checked by the `--check` scan and by reading samples, not line by line; the volume `smartcampaigncomposer-1_pgdata` (a different compose project name) was left untouched.

### Phase 8 test results (historical)


Phase 8 runs on 2026-12-06 against the Phase 8 tree later committed as `f47b81f`:

| Command | Result |
|---|---|
| `make check` (final run, after the last change) | **exit 0**; golangci-lint 0 issues; Go unit + integration suite passed (no Go code changed; counts not re-counted, last count Phase 6: 305 top-level, 586 subtests); web eslint and vue-tsc clean; vite build ok; **Vitest 13 files, 104 tests, 0 failures, 0 skips** (Phase 7: 1 file, 2 tests); compose config; test inventory unchanged |

Vitest per file (tests, `it.each` rows counted): `smsUnits` 24, `approval` 13, `sse` 9, `contentStream` 8, `FailureBreakdown` 8, `workflow` 8, `partialJson` 6, `steps` 6, `App` 5, `BucketTable` 5, `monitor` 5, `client` 4, `MonitorDashboard` 3. Earlier runs in the phase failed on: a vue-tsc error (`window` not typed, see the type note), the lost `open` event (real bug, fixed), a wrong expectation in the reconnect test, and an unused import (eslint).

Manual smoke test (not automated), 2026-12-06: `docker compose up -d --build` (all services, `LLM_PROVIDER=mock`, chaos off), the app at `http://localhost:3000` in the browser pane, through nginx: created a campaign, generated the segment (270 matched; SMS 180/76/11/3 and e-mail 190/71/8/1, each adding up to 270), generated content over SSE through nginx (saved as version 1, counter GSM-7 32/160), preview (sample `GSM-7 · 36/160`, 150/30 GSM-7/UCS-2, 0 violations), approved with the dialog (370 deliveries), dashboard reached "370 gönderildi · 0 başarısız", stream ended with `end`, health "Sağlıklı" with the worker as lock owner on both channels; a reload of `#/campaigns/<id>/segment` reopened the approved campaign read-only. The zero-count cancellation rows seen there led to the last change (rows with 0 are not clickable); that change is covered by Vitest only, the browser ran the image built before it.

What the Phase 8 tests do **not** prove: no automated test runs against the real API, nginx or a real browser (Vitest uses jsdom and a scripted `fetch`); the manual smoke test did not try chaos, retries, a deadline, cancellation during sending, a reconnect after a dropped stream, a `VERSION_MISMATCH` from a second tab, the deliveries list against the real API, or a slow real model; the real Claude API was not used (mock model); accessibility and layout were only looked at, not tested; the client-side unit counter is checked against the same boundary values as Go, not against Go itself.

### Phase 7 test results (historical)

Phase 7 runs on 2026-12-06 against the Phase 7 tree later committed as `42b6b69`:

| Command | Result |
|---|---|
| `make e2e-lint` | 0 issues (the first run reported one gofmt issue in `harness_test.go`, fixed with gofmt) |
| `make test-e2e` | **exit 0; 6 top-level tests, 0 subtests, 0 failures, 0 skips**; 204 s for the tests plus the binary build |
| `go test -race -count=2 -v -tags 'integration e2e' ./tests/e2e/` (same container as `make test-e2e`) | exit 0; 12 of 12 passed (each test twice); 405 s |
| `make check` | **exit 0**; golangci-lint 0 issues; Go unit + integration suite passed (no Go code outside `tests/e2e` changed; test counts were not re-counted in this phase, the last count is Phase 6: 305 top-level, 586 subtests); Vitest 2/2; compose config; test inventory unchanged |

Per e2e test (three runs: first `make test-e2e`, then `-count=2`):

| Test | Time | Measured |
|---|---|---|
| `TestAckLoss_TimedOutAcceptanceIsReplayedNotSentAgain` | 9 s | attempts `ambiguous`, `replayed`; 2 provider requests, 1 acceptance |
| `TestWorkerCrash_KilledDuringAnAcceptedRequestIsReplayedByTheNextWorker` | 12 s | row `in_flight` with an open attempt right after SIGKILL; then `lease_expired`, `replayed` |
| `TestConcurrentSameKey_OneAcceptanceAndIdenticalAnswers` | 3 s | 1 original + 19 replays, identical bodies, 1 window admission |
| `TestBulkChaos_NoDuplicatesAndEveryDeliveryFinishes` | 125–130 s | 2,000/2,000 sent; 2,427–2,468 provider requests; 202–235 cut connections, 108–113 5xx, 111–123 429; peak 23–40 new requests per calendar second per channel |
| `TestRate_AtMost100PerSecondPerChannelSeenByTheProvider` | 24–29 s | peak 91 per calendar second on both channels; 91–94 acceptances in a sliding 1 s window; `window_throttled = 0` |
| `TestRate_AgainstAProviderLimitOfExactly100EverythingIsSentOnce` | 19–24 s | all sent once; `window_throttled = 0` in all three runs (logged, not asserted); peak 90–91 per second |

Mutation checks (code restored after each, `git diff internal/` empty afterwards):
- A fresh `Idempotency-Key` per attempt (`internal/dispatch/provider.go`): the ack-loss and crash tests failed (5 ambiguous attempts, no record under the delivery id); the bulk chaos test failed with 2,248 acceptances for 2,000 deliveries, provider keys outside the campaign and 0 replays for 248 cut connections. Caught.
- Doubling the start gate and pacer rate (`internal/dispatch/dispatcher.go`): `TestRate_AtMost100…` failed with 175 per calendar second and 176–177 in a sliding window. Caught.

What the Phase 7 tests do **not** prove: the full `docker compose up` stack, nginx and SSE through a proxy (the binaries run on loopback inside the test container); the real Claude API (the API runs with the mock provider and the model is never called); network jitter, CPU throttling, a frozen process or a VM pause (the "≤100 at the provider" bound is conditional, see Phase 4); production timings (the tests shorten heartbeat, lease, send timeout and retry base); the sliding-window check uses acceptance times recorded by the provider after admission, so it counts accepted messages only and approximates arrival times; `cmd/migrate` and `cmd/seed`. The new CI `e2e` job passed on GitHub for `42b6b69` (job and step status only; logs not read).

### Phase 6 test results (historical)

Final run on 2026-12-06 against the Phase 6 tree later committed as `2a1c6c5` (after the row-lock test and the `approve.go` comment):

| Command | Result |
|---|---|
| `make check` (vet, golangci-lint v2.15.0, build, `go test -race -count=1 -tags integration ./...` against the compose Postgres, web lint/typecheck/build/Vitest, compose config, test inventory) | **exit 0**; golangci-lint 0 issues; Vitest 2/2. Earlier runs in the phase needed lint fixes (errcheck on test helpers, errorlint, gofmt, a De Morgan suggestion, the deprecated Prometheus Go collector, and a gofmt slip in the last comment edit) |
| `go test -race -count=1 -tags integration -json ./...` (counted from the JSON events) | **305 top-level tests, 586 subtests, 0 failures, 0 skips**; 19 packages pass, 9 have no test files (Phase 5 was 244 / 520) |

Per package, Phase 6 packages (top-level / subtests): `campaign` 35/21, `httpapi` 11/27, `health` 12/18; packages extended in Phase 6: `store` 15/63, `config` 13/33, `dispatch` 24/3.

New in Phase 6: `internal/campaign` (flow, approve, stats), `internal/httpapi` (11 top-level API tests over `httptest`), `internal/health` (unit: `classify` table, `ReadyHandler`, `LoopsCheck` with a fake clock, LLM config check, metrics hooks; integration: migrations and database checks, delivery health including lock owner and rates, metrics scrape from the database, `/readyz` independent of the provider), `internal/store` (`LatestVersion`/`AppliedVersion`), `internal/config` (`DELIVERY_DEADLINE`), `internal/dispatch` (Observer sees tick, lock, limiter rate, throttled and sent attempts). The API tests use the scripted mock model, not the real Claude API.

Mutation checks (code restored after each):
- Ignoring approval violations (`if false && len(violations) > 0`) made `TestApprove_OneOverlongMessageRollsEverythingBack` and `TestApprove_MissingVariableValueIsAViolation` fail. Caught.
- Removing `FOR UPDATE` from the campaign load: at first no test failed (under `REPEATABLE READ` the concurrent approvals still end with one fresh approval through the 40001 retry, so the outcome tests cannot tell). `TestApprove_LocksTheCampaignBeforeDoingAnyWork` was added: it holds the campaign row lock from another transaction and checks, through `pg_stat_activity`/`pg_blocking_pids` and `pg_locks`, that approval waits at its first statement and holds no write lock on `deliveries`. With the mutation it fails (approval then blocks at the `INSERT INTO deliveries`, whose foreign key check takes a key-share lock on the campaign row). Caught. The new test passed 5 of 5 runs with `-count=5` and is included in the final counts above.

What the Phase 6 tests do **not** prove: no real Claude API call (mock model only); no run of `cmd/api` or `cmd/worker` `main` (wiring, signals, ports) and no `docker compose up` of the full stack; SSE was read through `httptest`, not through nginx or a browser (nginx buffering of SSE is untested); load or timing of approving very large audiences; stability reruns (`-count=N`) were not done.

### Phase 5 test results (historical)

Run on 2026-12-06 against the Phase 5 tree later committed as `1b6289e`: `make check` exit 0; **244 top-level tests, 520 subtests, 0 failures, 0 skips** (Phase 4 was 200 / 494). New per package (top-level / subtests): `llm` 23/12, `llm/anthropic` 14/3, `llm/mock` 5/5, `llm/factory` 2/6. All unit tests. Mutation check: dropping the failed attempt from the repair history made 3 `llm` tests fail. Nothing called the real Claude API; the Anthropic backend was tested against a local `httptest` server with a hand-written SSE fixture, so the real stream, `tool_choice` on `claude-sonnet-5-5` and the quality of prompts and Turkish output remain **unverified**.

### Phase 4 test results (historical)

Run on 2026-12-05 against the Phase 4 working tree (after the review fixes) later committed as `0ad0d60`:

| Command | Result |
|---|---|
| `make check` (vet, golangci-lint v2.15.0, build, `go test -race -count=1 -tags integration ./...` against the compose Postgres, web lint/typecheck/build/Vitest, compose config, test inventory) | exit 0; golangci-lint **0 issues**; web Vitest 2 of 2 |
| `go test -count=1 -race -tags integration -v ./...` (compose Postgres, through Docker) | **200 top-level tests, 494 subtests, 0 failures, 0 skips** |
| `go test -race -tags integration -count=3 -v` on `./internal/dispatch/ ./internal/ratelimit/ ./internal/delivery/...` | passed (stability check; not a proof that no flake exists) |
| `go test -count=1 -race` (no build tag) on `ratelimit`, `delivery`, `dispatch` | 26 top-level tests, 0 failures (the 40 integration tests are not part of it) |

Per package (top-level / subtests): `audience` 14/23, `config` 12/33, `contact` 3/0, `content` 25/211, `delivery` 27/53 (6 unit + 21 integration), `dispatch` 23/3 (4 unit + 19 integration), `httpserver` 3/2, `mockprovider` 40/39, `ratelimit` 16/0, `seed` 8/0, `segment` 15/67, `store` 14/63.

Mutation check: pointing claim and pre-send at the pool instead of the lock session made both fence tests (`TestSession_OldOwnerCannotClaimOrPreSendAfterLosingTheLock`, `TestSession_LockLostBetweenOwnershipCheckAndCommit`) fail; the code was restored.

Measured in the dispatch integration tests (real Postgres, real mock provider, `-race`; timings vary per run):
- 60 requests at 20/s: at most 19 HTTP starts in any sliding 1 s window (asserted bound: the limit itself, 20).
- SMS at 15/s and e-mail at 20/s at the same time: each channel stayed within its own limit (at most 15 and 19 per 1 s window); combined 22–29 per window; neither channel waited for the other.
- Full rate against a provider limit of exactly 100/s: `window_throttled = 0`; at most 90–91 client starts in a 1 s window under `-race` (pre-send latency, not the gate, is the ceiling there).
- Lock loss through `pg_terminate_backend` at rate 50: gap between the old owner's last start and the new owner's first start 2.44–2.52 s; at most 46 starts in any 1 s window across both owners.
- Fence test without grace or heartbeat: after its session was gone the old owner started 0–1 requests (a reservation already admitted before the loss), no new pre-send committed.
- Concurrent `Start`/`Undo` on one reservation (40 races): exactly one wins every time (Start won 12–17).

What the Phase 4 tests do **not** prove: the provider-side bound assumes the delay between the gate and the provider's arrival varies by less than 50 ms; this was not tested under network jitter, CPU throttling or a VM pause. The handover grace was only tested with a live old process, not with a frozen one, a GC pause or a stopped monotonic clock between the expiry check and the HTTP start. The network-partition case (keepalive, ~25 s) was not simulated. No run used production timings (2 s / 1 s heartbeat, 100/s, 30 s lease). `cmd/worker` itself has no automated test and was not started with `docker compose`.

### Phase 3 test results (historical)

Run on 2026-12-05 against the Phase 3 tree later committed as `a9e806a`:

| Command | Result |
|---|---|
| `make check` (vet, golangci-lint v2.15.0, build, `go test -race -count=1 -tags integration ./...` against the compose Postgres, web build and Vitest, compose config, test inventory) | exit 0; golangci-lint **0 issues**; web Vitest 2 of 2 |
| `go test -count=1 -race -tags integration -v ./...` (same database, run through Docker) | 134 top-level tests, 438 subtests, **0 failures, 0 skips** |
| `go test -race -tags integration -count=5 ./internal/mockprovider/` | passed, run after the per-key lock was added (stability check, not a proof of absence of flakes) |
| `go test -count=1 -race ./internal/mockprovider/` (no build tag) | 20 top-level tests, 39 subtests, 0 failures; the 20 integration tests are not part of it |

Per package (top-level / subtests): `audience` 14/23, `config` 12/33, `contact` 3/0, `content` 25/211, `httpserver` 3/2, `mockprovider` 40/39, `seed` 8/0, `segment` 15/67, `store` 14/63. `config` grew by 3 top-level tests (mock provider defaults, overrides, validation); `mockprovider` is new (20 unit + 20 integration tests).

Two checks beyond the suite: deliberately removing the slot release and, separately, the per-key lock made `TestSend_TwoProcessesRaceOnOneKeyAndTheLoserGivesItsSlotBack` and `TestSend_ConcurrentSameKeyAcceptsExactlyOnce` fail, then the code was restored. A manual smoke test built the `mock-provider` image with `docker compose up -d --build mock-provider` and used `curl` for accept, byte-identical replay with `Idempotent-Replay: true`, 422 for a different payload, `/admin/stats`, `/admin/reset`, and 404 on `/admin/stats` with `PROVIDER_ADMIN` unset. That smoke test is not automated.

Go packages **without tests** (current): `cmd/api`, `cmd/worker`, `cmd/mockprovider`, `cmd/migrate`, `cmd/seed` (wiring only), `migrations` (exercised through `internal/store`), `internal/testutil/pgtest`, `internal/delivery/deliverytest` and `internal/campaign/campaigntest` (test helpers). `cmd/worker`'s behaviour runs through the `internal/dispatch` integration tests, but `main` (signals, `/healthz`, `/readyz`, `/metrics`, both dispatchers together) is not tested; the same holds for `cmd/api`.

`audience` SQL paths run only with `-tags integration`; plain `go test ./...` does not execute them.

## Open items

Decisions and work that are not done:
- **Whole-campaign rejection on one over-limit recipient** (approval step 4, ARCHITECTURE §6): kept as designed. Skipping and reporting that recipient instead is an open product question (`DECISIONS.md`, open questions).
- Open questions from `DECISIONS.md`: pause/resume and manual re-send, delivery webhooks, background approval job (`approving` state), quiet hours and İYS checks, at-most-once mode for providers without idempotency.
- **CI of the commit that contains this update** is not recorded here (it runs after the push). `c1863bc` has no completed run of its own (the next docs push followed right after); `95d5d1a` is green (run #21).
- **Cancel transaction race (D-18)** is documented but not fixed: up to 36 messages in a 6,317-delivery test went out after the cancel's transaction start. The candidate fix is untested.
- **Session 07 (Phase 9) is incomplete in `ai-sessions/`, by decision.** `07-….md` ends at the Markdown export made before the monitor fix, the D-18 record, the export scrubbing and the final documentation pass. The developer decided not to add its zip; `exports/` holds sessions 01–06 only. This final session (review and delivery) is not exported either.
- Only the Claude Code sessions stored on this machine are exported; any conversation outside them is not in `ai-sessions/` and was not recreated.
- The repository URL in this file and in `docs/PROJECT_CONTEXT.md` contains the GitHub login (it is the public repository address, kept on purpose). The developer's full name was removed from `docs/PROJECT_CONTEXT.md` (§7, "Git identity" row) before the Phase 9 commit.
- `docs/PROJECT_CONTEXT.md` §6 to §8 still say Phase 2 is uncommitted and next. It is a historical hand-over; this file is authoritative for status. It was not rewritten, by instruction.

Not verified:
- CI job logs (test counts and skips on GitHub); only job statuses were read. Whether the code commits would pass alone is inferred from the next green run, not observed.
- The real Claude API: `anthropic-sdk-go` is now in `go.mod` and tested against a local fake server only (see Phase 5 test results).
- The full `docker compose up` stack is checked only by hand (Phase 8 and Phase 9 smoke tests); there is no automated browser or full-stack test.

## Known technical limitations and debt

Phase 8:
- **The client-side SMS counter is a copy of Go** (`lib/smsUnits.ts` vs `internal/content/sms.go`) and can drift; only shared boundary values guard it. It is labelled "tahmini"; preview and approval decide. Its template worst case assumes 30 characters per variable (the server uses real audience maxima) and does not model a value that switches GSM-7 to UCS-2.
- **The subject counter counts characters of the template**, not of rendered subjects (variables excluded); the server's checks decide.
- `unsupported_criteria` is visible only right after generation (not stored, D-21).
- `tsconfig.vitest.json` has no DOM library, so browser globals are reached through `lib/hash.ts` and tests cast DOM elements. Adding `"DOM"` to that config (outside Phase 8) would remove the workaround.
- The dashboard polls delivery health every 5 s in addition to the stats stream; the stream reconnect delays (1, 2, 5, 10 s) are constants.
- Segment editing is a raw JSON textarea, not a structured editor; errors come from the server's validator.
- No end-to-end browser test exists (no Playwright or similar); see the smoke test above.

Phase 7:
- **The e2e suite is slow and not part of `make check`**: about 3.5 minutes of tests plus the `-race` build of three binaries; it runs only through `make test-e2e` and its own CI job. The bulk chaos test alone takes ~130 s.
- **Throughput under chaos 429s is low, by design.** With 5 % injected 429s the pacer halves its rate on each one (floor 10/s) and recovers by 10/s every 5 s (D-10), so the bulk test peaks at 23–40 requests per second per channel. A mock 429 here is not real overload, but the worker cannot tell. Not a bug; worth knowing for demos with chaos on.
- **Timing-based tests**: the crash test needs the SIGKILL to land within the 2 s send timeout after the provider commits (it polls every 5 ms and fails with an explicit message otherwise); the rate test requires a peak of at least 50/s to show it ran under load. Both passed 3 of 3 runs locally (Docker on macOS) and the one CI run for `42b6b69`; a slower runner could still fail them.
- Free ports are picked by listening on port 0 and closing it before the process binds; another process could take the port in between (start-up then fails visibly, it does not hang).
- `tests/e2e` is invisible to `make test-inventory` and to the general `make lint` (both use only the `integration` tag); `make e2e-lint` covers it.

Phase 6:
- **No authentication, by design** (case-study scope). Anyone who can reach the API can create, approve and cancel campaigns. README (Phase 9) must say so (see the requirement above).
- **One over-limit or rule-breaking recipient rejects the whole approval** (open product question, unchanged).
- **`unsupported_criteria` from the model is returned by `segment/generate` but not stored**; a later `GET` does not show it.
- Editing the segment by hand returns the campaign to `segment_ready` and bumps the segment version; the stored content is kept, but approval is allowed only from `content_ready`, so the user must save content again (`PUT /content` or generate) before approving; approval then re-renders against the new audience.
- **LLM timeout is per call**, so a content generation with two repairs can take up to 3 × `LLM_TIMEOUT`; the SSE stream shows `repair` events meanwhile, `segment/generate` is synchronous with no progress.
- **Correctness of concurrent approval does not depend on the row lock**: it rests on `REPEATABLE READ`, the final `UPDATE campaigns` inside the same transaction (first updater wins, others get 40001) and the unique key with `ON CONFLICT DO NOTHING`. The lock decides who wins (approval over a concurrent edit), avoids rendering the audience for nothing and avoids exhausting the 3 retries, after which the error would surface as a 500 (40001 has no API mapping). Moving the final `UPDATE` out of the transaction or lowering the isolation would break the guarantee; nothing but this note guards against that.
- Approval holds all recipients in memory and renders them inside one transaction (fine for thousands, as designed in §6; not measured for hundreds of thousands).
- `scc_deliveries_total` and `scc_queue_depth` are computed from the database on each scrape (3 s limit): correct across restarts and processes, but not cheap on a very large `deliveries` table. The hook metrics (`scc_send_*`, `scc_throttled_total`, `scc_limiter_rate`, `scc_dispatch_lock_held`) are per process and reset on restart.
- `/api/v1/health/delivery` classifies from the last 60 s of recorded attempts (at least 5 needed, else `unknown`); thresholds (0.9 healthy, 0.5 degraded) are constants, not configuration. It never calls the provider.
- The worker `/readyz` requires each dispatcher loop to have ticked within 15 s; holding the channel lock is not required.
- SSE has no heartbeat comments; an idle proxy timeout during a long model call is untested.
- Not verified against the real Claude API; see Phase 5.

Phase 5:
- **Not tried against the real API** (see above). Prompt wording, the loose tool schema and the Turkish message quality are untested; the first real run may need prompt changes.
- **Per-call timeout, not per-request.** With 2 repairs the worst case is 3 × `LLM_TIMEOUT` (3 minutes at the default 60 s) plus the model's own time; Phase 6 should bound the HTTP request or show progress.
- **A segment is still only validated, not tried on data.** A valid but silly segment (for example everyone) is accepted; the audience preview (Phase 6) is the user's check.
- **Repair covers validation failures only.** Truncated output (`max_tokens`: 2048 for a segment, 4096 for content), a missing tool call, a stream cut-off and API errors end the call with an error and no retry. There is no retry on 429/529 either (SDK retries are off on purpose).
- Segment issue paths exist in two forms: relative to the segment (`SegmentProposal.Issues`, for the UI) and relative to the tool input (`Attempt.Issues`, what the model saw). Phase 6 must store the second as `validation_errors` or convert deliberately.
- Token usage in `Usage` counts input tokens reported by the API per attempt; prompt-cache fields are ignored (no caching is used).
- The content estimate uses `ContentRequest.MaxValueLen` or `DefaultMaxValueLen = 30`; Phase 6 should pass real maxima.
- The mock's default fixtures understand a few Turkish keywords only (`sepet`, `satın alma`, `almayan`, `yaş`, city codes and names).

Phase 4:
- **New work after a lock loss is fenced by the database; already admitted reservations by time.** Claim and pre-send commit only on the lock session, so the old owner cannot reserve anything after losing the lock. A reservation it made before the loss may still start until its `ReservationTTL` (2.1 s) runs out; the new owner's grace (default 4 s) covers that. This holds only if both workers run the same code constants, the monotonic clock keeps running, and the process does not freeze between the expiry check and the HTTP start. A frozen process can still exceed the channel rate briefly during a handover. Duplicate acceptance is still prevented by `lease_token` fencing and provider idempotency.
- **The heartbeat timeout really loses the lock.** If the `pg_locks` query times out, pgx closes the connection, which releases the advisory lock; the worker then stops and re-acquires. Not a false alarm, but a slow database can cause handovers.
- **The 100/s bound is exact at the client, conditional at the provider.** The start gate records at most N starts in any 1.05 s window, hence at most N in any 1 s window. The provider sees at most N per second only if the delay from the gate to its arrival varies by less than 50 ms (TCP retransmission, CPU throttling or a VM pause can exceed that); a resulting 429 slows the pacer down and is retried. The margin costs about 4.8 % (at most ~95.2/s). Throughput is also limited by pre-send latency: ~91/s was measured under `-race` against a limit of 100.
- **Consent and cancellation window** between pre-send commit and the HTTP start is at most `ReservationTTL` (2.1 s), normally one pacer interval plus the gate wait (D-09, D-18). A cancellation during that wait is honoured by the undo (`cancelled/campaign_cancelled`); a consent revoked during it is not re-checked.
- **Over-counting remains for crashes.** A process that dies between pre-send commit and the HTTP start leaves an `in_flight` row that is reclaimed as ambiguous (D-17). If an undo itself fails (database error during shutdown), the reservation stays settled and the row comes back after the lease expires, counted as ambiguous. `delivery_attempts` is not append-only: an undo deletes the open attempt record of a request that never started.
- A response whose status arrived but whose body could not be read is classified ambiguous. A sent row keeps the previous attempt's `last_error_code` as history.
- `cancelled_outcome_unknown` for a dead worker's row is applied by the campaign finisher only after the lease expires (30 s by default), so a cancelled campaign can show non-terminal rows for that long.
- Fixed intervals (idle poll 500 ms, lock retry 2 s, handover margin 1 s, DB timeout 10 s, sweeper 10 s, finisher 5 s) are constants, not configuration.
- Metrics and the worker `/readyz` arrived in Phase 6.
- The jitter source for backoff is `math/rand/v2` (not cryptographic; deliberate, with a lint exception).

Phase 3:
- **Counters, the per-key request numbers and chaos rules live in memory** and vanish on restart or `POST /admin/reset`. Only `idempotency_records` is persistent. After a restart `nth_request_for_key` starts again at 1 for an existing key.
- **Chaos determinism is per key, not global.** For a given seed, key and attempt number the decision is always the same, but the numbering of *concurrent* requests with the same key follows arrival order, delays use the real clock, and window 429s depend on real time. Only the sliding window is tested with a fake clock.
- **The mock provider is a single instance by design, and its rate-limit window is per process.** Two instances with `PROVIDER_RATE_LIMIT=100` would together accept up to 200 requests per second per channel, and `/admin/stats` would not sum them. Compose runs one instance, but nothing enforces it. The 100 messages/second/channel guarantee belongs to the sender (per-channel advisory lock, single pacer and start gate, implemented in Phase 4); the provider window only cross-checks it. No test measures multi-instance throughput. Recorded in `ARCHITECTURE.md` §7.8 and `DECISIONS.md` D-12.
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

Carried over from earlier phases (full list in `docs/PROJECT_CONTEXT.md` §10): single DB role, so delete protection on `deliveries` is a trigger and `TRUNCATE` bypasses it; the compose Postgres publishes port 5432 by default (`POSTGRES_HOST_PORT` overrides); `PROVIDER_DATABASE_URL` is now used by the mock provider (Phase 3).

## Next

All phases in [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md) are done. Delivery is complete: the final documentation and the six scrubbed exports are committed and pushed. The remaining check is the CI run of that last commit. Nothing else is planned; the open questions in `DECISIONS.md` are out of the case scope.

# Smart Campaign Composer

A marketer writes a campaign request (brief) in natural language; Claude turns it into a validated audience segment and SMS/e-mail content; a human previews, edits and approves it; the approved messages go through an asynchronous queue to a mock provider, and delivery status is shown live.

> [!WARNING]
> **This project is a demo.** The API has **no authentication**: anyone who can reach it can create, approve and cancel campaigns. The system is **not designed for real user data or real message sending**. Messages only go to a fake provider (`mock-provider`), and the customer data is generated, deterministic fake data. Do not run it in an environment reachable from the internet.

## Contents

- [Quick start](#quick-start)
- [Usage](#usage)
- [Configuration](#configuration)
- [Architecture summary](#architecture-summary)
- [How the case requirements are met](#how-the-case-requirements-are-met)
- [Tests](#tests)
- [Limitations and what is not verified](#limitations-and-what-is-not-verified)
- [Documents](#documents)
- [AI sessions](#ai-sessions)

## Quick start

All you need is Docker (with Compose v2). No `.env` file is required; the default LLM provider is `mock`.

```bash
docker compose up --build
```

This starts PostgreSQL, applies the migrations (`migrate`), loads 5,000 fake users (`seed`), then starts the `api`, `worker`, `mock-provider` and `web` services.

| Address | Service |
|---|---|
| http://localhost:3000 | Web UI (nginx, forwards `/api` to `api`) |
| http://localhost:8080 | `api`: REST + SSE, `/readyz`, `/metrics`, `/api/v1/health/delivery` |
| http://localhost:8081 | `worker`: `/healthz`, `/readyz`, `/metrics` |
| http://localhost:8090 | `mock-provider`: `/sms/send`, `/email/send` (admin endpoints off by default) |
| localhost:5432 | PostgreSQL (`scc` / `scc`; change the port with `POSTGRES_HOST_PORT`) |

Stop with `docker compose down`; to delete the database as well, use `docker compose down -v` (or `make down`). The seed is skipped when users already exist; delete the volume to load it again from scratch.

## Usage

1. At http://localhost:3000, enter a campaign name, a brief and the channels. Example brief (the UI and the generated messages are in Turkish):
   `Son 30 günde sepete ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Ton samimi ama kısa olsun.`
   ("Send a 30% discount reminder to users in Istanbul who added to cart in the last 30 days but did not buy. Friendly but short tone.")
2. **Segment:** The model proposes the segment as a JSON rule. The backend validates it, produces a Turkish explanation and shows a bucket table per channel: eligible, no consent, missing address, invalid address. The rule can also be edited by hand.
3. **Content:** SMS and e-mail content streams in live over SSE. Encoding (GSM-7/UCS-2), unit count and violations are shown; the text can be edited by hand.
4. **Preview and approval:** The rendered text for a sample recipient and audience-wide statistics are shown. After the confirmation dialog, the recipients and their personalised messages are stored as an immutable snapshot.
5. **Monitoring:** Live counters, throughput, a breakdown of failure reasons, the delivery list with attempt history, delivery health and the owner of each channel lock. The campaign can be cancelled while it is sending.

The `mock` provider builds a deterministic proposal from keywords in the brief (`sepet`, `satın alma`/`almayan`, `yaş`, city names and codes). The event window is the first explicit "N gün" in the brief (for example "son 5 günde"), clamped to 1–365, and 30 days when there is none; it does not interpret phrases such as "geçen hafta". It never calls a real model, but the real streaming, validation and repair-loop code still runs.

**Trying chaos:** `mock-provider` can produce errors, delays and 429s. For example, in `.env`:

```dotenv
CHAOS_5XX_RATE=0.05
CHAOS_429_RATE=0.05
CHAOS_DROP_AFTER_ACCEPT_RATE=0.05
LATENCY_MAX=200ms
PROVIDER_ADMIN=true
```

With `PROVIDER_ADMIN=true`, `GET http://localhost:8090/admin/stats` and `/admin/messages` show what the provider saw. On a 429 the worker halves its rate and recovers slowly, so with chaos on, a throughput well below 100/s is expected behaviour.

## Configuration

All variables and their defaults are in [`.env.example`](.env.example); the full list is in [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) §3.

| Variable | Default | Note |
|---|---|---|
| `LLM_PROVIDER` | `mock` (compose) | **Required.** `mock` or `anthropic`. Any other value stops the service from starting. |
| `ANTHROPIC_API_KEY` | empty | Required when `LLM_PROVIDER=anthropic`. If empty, `api` does not start; there is **no silent fallback to mock** (D-06). |
| `LLM_MODEL` | `claude-sonnet-5-5` | |
| `RATE_LIMIT_PER_CHANNEL` | `100` | Messages per second per channel, at most 100. |
| `DELIVERY_DEADLINE` | `30m` | Time allowed for delivery after approval; past it, `retry_deadline_exceeded`. |
| `CHAOS_*`, `LATENCY_*`, `PROVIDER_*` | `0` / off | Mock provider behaviour. |

To run against the real Claude API, copy `.env.example` to `.env`, set `LLM_PROVIDER=anthropic` and put the key in `.env`. `.env` is not tracked by git. The key never appears in the logs (checked by the `internal/config` tests). **Note:** the Anthropic backend was tested only against a recorded SSE fixture and a local test server; it has never been run against the real API (see [Limitations](#limitations-and-what-is-not-verified)).

## Architecture summary

```
┌──────────────┐  REST + SSE   ┌──────────────────────────┐        ┌───────────────┐
│ web          │ ────────────▶ │ api (Go)                 │ ─────▶ │ LLM provider  │
│ Vue 3 + TS   │ ◀──────────── │ campaigns, segment,      │        │ anthropic|mock│
│ nginx        │               │ content stream, approve  │        └───────────────┘
└──────────────┘               └────────────┬─────────────┘
                                            │
                                    ┌───────▼────────┐
                                    │ PostgreSQL 17  │ scc: users, consents, events,
                                    │                │ campaigns, deliveries (= queue),
                                    │                │ delivery_attempts, llm_calls
                                    └───────▲────────┘
                                            │ claim / pre-send / result tx, advisory lock
                               ┌────────────┴─────────────┐  HTTP + Idempotency-Key ┌──────────────┐
                               │ worker (Go)              │ ──────────────────────▶ │ mock-provider│
                               │ dispatcher per channel:  │ ◀── 200/4xx/429/5xx ─── │ chaos, dedup,│
                               │ lock→pacer→gate→HTTP     │                         │ provider DB  │
                               └──────────────────────────┘                         └──────────────┘
```

- **Go backend** (`cmd/api`, `cmd/worker`, `cmd/mockprovider`, one-shot `cmd/migrate` and `cmd/seed`); shared code under `internal/`.
- **PostgreSQL is both the database and the queue** (`FOR UPDATE SKIP LOCKED`, no Redis). Approval and the creation of delivery rows are one transaction; queue and status live in the same row (D-02).
- **`api` and `worker` share only the database.** There is no direct channel between them.
- **Vue 3 + Pinia + TypeScript** UI behind nginx. Live updates arrive over SSE (`fetch` + `ReadableStream`, D-14).
- **CI:** GitHub Actions. Go build, vet, lint, unit and integration tests; frontend lint, typecheck, tests and build; compose validation and image builds; a separate end-to-end (e2e) job.

Campaign states: `draft → segment_ready → content_ready → sending → completed | cancelled`. Delivery states: `pending → leased → in_flight → sent | failed | skipped | cancelled`, with `retry_scheduled` between attempts.

## How the case requirements are met

| Requirement | Solution | Decision |
|---|---|---|
| LLM output is never executed as SQL | The model only proposes a JSON AST (fields and operators are whitelisted). The backend validates shape and meaning, and our own compiler produces parameterised SQL; values are passed as `$n`. Injection attempts are tested in unit tests and against a real database. | D-03, D-19 |
| Structured, validated AI output | A single forced tool (`tool_choice`), strict parsing, `segment.ValidateProposal` and content validation. Errors go back to the model as a tool result; at most 2 repair rounds, then a human fixes it. Every attempt is written to `llm_calls`. | D-04, D-05, D-20 |
| Tests run without a real API key | `LLM_PROVIDER=mock`. The mock goes through the same validation and repair engine (`llm.Engine`). | D-06 |
| No message through a channel without consent | Consent is checked in three places: preview, approval, and right before sending in a single transaction guarded by `lease_token`. No consent row means no consent. | D-09, D-16 |
| SMS 160 characters, e-mail subject 80, `{{first_name}}` | Template parser and single-pass rendering. SMS must fit one segment: 160 units in GSM-7, 70 in UCS-2, **measured on each recipient's rendered text**. The approval transaction renders every recipient and checks them exactly. | D-07, D-19 |
| Human approval | Approval copies the recipients and personalised content into `deliveries` as an immutable snapshot; triggers prevent changing or deleting it. | D-08 |
| Asynchronous queue, at most 100 messages/s per channel | A PostgreSQL advisory lock per channel, a single pacer (burst 1) in the lock owner, and a sliding-window gate right before the HTTP start (≤ N per 1.05 s). | D-10 |
| The same message never goes twice to the same person | `deliveries.id` is the `Idempotency-Key`, unchanged across attempts. The provider writes its idempotency record in the same transaction that accepts the message; a repeat gets the first response back unchanged. In addition: one delivery per channel and recipient, and `lease_token` fencing. | D-12, D-17 |
| Retry strategy | At most 8 attempts in total (429s included, DB `CHECK`), at most 5 errors, full-jitter backoff (1 s–60 s), `Retry-After` capped at 300 s, 30-minute delivery deadline. The failure reason is reported in `final_reason`. | D-11 |
| Campaign cancellation | Pending deliveries are cancelled at once; requests already on the wire record their real result; those whose outcome cannot be known become `cancelled_outcome_unknown`. Requests reserved while the cancel transaction is still running are still sent (see Limitations). | D-18 |
| Live status, metrics, health checks | SSE dashboard; Prometheus `/metrics`; `/healthz` and `/readyz`; provider-independent `/api/v1/health/delivery`. | D-13, D-14, D-21 |
| Seed and a mock provider with chaos | 5,000 deterministic users with deliberately missing or invalid addresses and missing or revoked consents. The provider produces 5xx, 429, delays and "accept, then drop the response"; decisions are deterministic per seed and key. | D-12, D-16 |

**Out of scope** (including the case's bonus items): scheduled sending, A/B variants, content per user language, authentication and multi-tenancy, delivery webhooks, pause and resume, manual re-send of failures. The CI pipeline bonus is done.

## Tests

Every `make` target works with only Docker: when Go 1.27, golangci-lint v2.15.0 or Node 22 is missing locally, the same versions run in containers (`make toolchain` shows which one is used).

```bash
make test
```

`make test`: Go unit and integration tests (`-race`; starts the compose Postgres by itself, each test opens its own throwaway database) and frontend tests (Vitest).

| Command | What it does |
|---|---|
| `make test` | Go unit + integration (`-race`) and Vitest |
| `make check` | Everything CI runs: lint, build, `make test`, compose validation, test inventory |
| `make go-test` | Go unit tests only (no database) |
| `make test-e2e` | `tests/e2e`: builds the `api`, `worker` and `mock-provider` binaries with `-race` and runs them as real processes. Covers a lost response after acceptance, a worker killed with SIGKILL, 20 concurrent requests with one key, 2,000 messages under chaos, and ≤ 100 per second seen by the provider. Takes a few minutes; not part of `make test` |
| `make lint` / `make e2e-lint` | golangci-lint, go vet, eslint, vue-tsc |
| `make help` | All targets |

Integration tests **fail, they do not skip**, when the database is missing. Go packages without tests (`cmd/*` wiring and test helpers) are listed explicitly by `make test-inventory`. Test counts and what each phase does not prove are in [`docs/PROGRESS.md`](docs/PROGRESS.md).

## Limitations and what is not verified

- **Never run against the real Claude API.** The Anthropic backend (`anthropic-sdk-go`) was tested with a local `httptest` server and a hand-written SSE fixture. Prompt behaviour on the real model, the quality of the Turkish text and `tool_choice` on `claude-sonnet-5-5` are not verified; the first real run may need prompt changes.
- **No authentication** (deliberate, demo scope; see the warning above).
- **Cancelling a large campaign is not instantaneous.** The cancel runs as one transaction under `READ COMMITTED`; until it commits, workers can still reserve rows it has not reached yet, and the cancel then skips those rows because they are already in flight. They are sent normally and their real result is recorded. In a full-stack test with 6,317 deliveries, 36 messages were sent with a send time after the cancel's start time; the latest of those requests was reserved 304 ms after the cancel began. There was no duplicate send or consent violation. "No new send after a cancel" therefore holds from the cancel's commit, not from the request. A fix (locking the campaign row in pre-send) was considered and **not implemented or tested**. See D-18.
- **The 100/s limit is exact at the sender, conditional at the provider.** The gate guarantees at most N starts in any 1-second window of the start times it records. The provider also seeing ≤ N depends on the gate-to-arrival delay varying by less than 50 ms. Network jitter, CPU throttling or a VM pause can exceed it; then a 429 comes back, the rate drops and the request is retried. A duplicate acceptance still cannot happen.
- **One recipient over the limit rejects the whole approval.** Skipping and reporting that recipient instead is left as an open product question.
- **Consent window:** consent revoked between the pre-send check and the HTTP start (normally ~10 ms, at most 2.1 s) is not caught for that request.
- **Scale:** approval renders all recipients in memory inside one transaction. Designed for thousands of recipients; not measured for hundreds of thousands.
- **The mock provider is a single instance.** Its sliding window and counters live in process memory; only the idempotency records are persistent.
- **No automated browser test.** Frontend tests run on jsdom with a mocked `fetch`; the real stack (SSE behind nginx) was tried with a manual smoke test.

Full list: [`docs/PROGRESS.md`](docs/PROGRESS.md) "Known technical limitations and debt" and [`DECISIONS.md`](DECISIONS.md) "Açık sorular" (open questions).

## Documents

The design documents are written in Turkish.

| File | Contents |
|---|---|
| [`DECISIONS.md`](DECISIONS.md) | Decision records (D-01…D-22): context, alternatives, rationale, accepted risks; open questions |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | Design: components, data model, state machines, approval transaction, delivery pipeline, LLM layer, API, test strategy |
| [`docs/DEVELOPMENT_PLAN.md`](docs/DEVELOPMENT_PLAN.md) | Phases, file boundaries and verification tests |
| [`docs/PROGRESS.md`](docs/PROGRESS.md) | Current status, test results, open items and technical debt (English) |
| [`ai-sessions/`](ai-sessions/README.md) | Claude Code sessions from the development process |

## AI sessions

The project was built with Claude Code, phase by phase: analysis and design first, then for each phase a plan, the user's approval, implementation, tests and a report. Scrubbed transcripts of the sessions and the export method are in [`ai-sessions/README.md`](ai-sessions/README.md). API keys and personal data have been removed.

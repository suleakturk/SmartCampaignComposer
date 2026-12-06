# CLAUDE.md — Smart Campaign Composer

Instructions for Claude Code. Read this file first in every session, then `docs/PROGRESS.md`.
This file holds working rules and pointers only. It does not restate the design, the decisions or the status.

## What this project is

The Insider One AI Developer Case Study (2026): a marketer writes a campaign brief in natural language; Claude turns it into a validated audience segment and SMS/email content; a human previews, edits and approves; approved messages go through an asynchronous queue (max 100 messages/second per channel, never the same message twice to one person, designed retries) to a mock provider; delivery status is shown live. LLM output is never executed as SQL, and no message goes through a channel the user has not consented to.

Shape: Go backend (`api`, `worker`, `mock-provider`, one-shot `migrate` and `seed`), PostgreSQL 17 as database and queue (`SKIP LOCKED`, no Redis), Vue 3 + TypeScript frontend behind nginx, Docker Compose, GitHub Actions CI. Full design: `docs/ARCHITECTURE.md`.

## Stack

Go 1.27, pgx v5, goose (embedded migrations), PostgreSQL 17, Claude API (model `claude-sonnet-5-5`, SDK `anthropic-sdk-go` v1.84.0, added in Phase 5), Vue 3.5 + Pinia + Vite + TypeScript + Vitest + ESLint, golangci-lint v2.15.0, Docker Compose. Versions and the Docker fallback for missing local tools are in the `Makefile`.

## Where things live (one responsibility per file)

| File | Responsibility |
|---|---|
| `CLAUDE.md` | Working rules and reading order (this file) |
| `docs/PROGRESS.md` | **Current status**: what is done, test results, open items, technical debt, next phase, last commit |
| `docs/DEVELOPMENT_PLAN.md` | Phase list: scope, file boundaries and verification tests of each phase |
| `docs/ARCHITECTURE.md` | Design: components, data model, state machines, pipelines, API, test strategy |
| `DECISIONS.md` | Decision records (D-xx) with context, alternatives and consequences, plus open questions |
| `docs/PROJECT_CONTEXT.md` | Hand-over summary written after Phase 1. Useful for the case requirements and the stack. Its status sections (§6–8) are out of date; `docs/PROGRESS.md` is authoritative for status |

If two documents disagree: `ARCHITECTURE.md`, `DECISIONS.md` and `DEVELOPMENT_PLAN.md` win over `PROJECT_CONTEXT.md`; actual code and git history win over every document about what exists. State any contradiction you find to the user instead of assuming.

## Reading order at the start of a session

1. `docs/PROGRESS.md` (where we are, what is next, open issues).
2. The phase row in `docs/DEVELOPMENT_PLAN.md` for the next phase.
3. The `ARCHITECTURE.md` sections that phase touches, and any `DECISIONS.md` entries it cites.
4. `git log` and `git status`, to confirm the repository matches `PROGRESS.md`.

## Working rules

- **Phases run in order and stay in scope.** Implement only the phase the user names. Touch only the files that phase owns (see its row in `DEVELOPMENT_PLAN.md`). No features from later phases, no architecture changes that the phase does not need. Do not redo finished phases.
- **Inspect before building.** Before each phase, read the existing code the phase builds on, and compare it with the documents. Report contradictions; do not paper over them.
- **Registered decisions are binding.** Change one only by writing a new or amended entry in `DECISIONS.md` and the matching part of `ARCHITECTURE.md`, and tell the user.
- **Test at the end of every phase** and report: the commands run, counts of tests and subtests, failures and skips, files changed, deviations from the plan, and what was not verified. `make check` is what CI runs; `make go-test` is the fast unit run; `make test-integration` needs Docker.
- **Be honest about coverage.** Never present untested or unverified work as finished. No empty or placeholder tests. Packages without tests are listed, not hidden. Integration tests must fail, not skip, when the database is missing. Say plainly what a test does not prove.
- **Do not claim what you have not observed.** For example GitHub Actions results, behaviour of the real Claude API, or a push to the remote, unless you actually checked.
- **Update `docs/PROGRESS.md` when a phase is completed** (see below), and update `ARCHITECTURE.md`, `DECISIONS.md` and `DEVELOPMENT_PLAN.md` when a phase refines the design.
- **Never start the next phase without the user's explicit approval.** After finishing a phase, stop and report.

## Keeping `docs/PROGRESS.md` honest

At the end of each phase, update it from facts only:
- completed work taken from the real diff and `git log`, not from memory;
- test results from a run you just did (counts, failures, skips), with the command;
- open items, known limitations and technical debt, including the unflattering ones;
- the next phase and its scope, copied from `DEVELOPMENT_PLAN.md`;
- last commit hash, only when the user has actually committed it (it is the user's commit, so before that, say "not committed").

## Language and style

- Talk to the user in **Turkish**.
- Code, comments, commit-message drafts and technical documentation may be in English. The existing design documents (`ARCHITECTURE.md`, `DECISIONS.md`, `DEVELOPMENT_PLAN.md`) are in Turkish; keep each file in its current language when editing.
- Keep to the existing code style and the lint configuration in `.golangci.yml`; `make lint` must be clean.

## Git

The user makes every commit and every push. Do not run `git commit`, `git push`, `git add` for the purpose of committing, `git commit --amend`, rebases or branch changes on your own. When asked, draft a commit message and stop. Do not stage or commit secrets (`.env`, API keys).

## Secrets and data

No API keys, tokens or personal data in code, docs, tests, logs or commits. `.env.example` holds placeholders only. The case requires `ai-sessions/` exports to be scrubbed of keys and personal data before they are committed.

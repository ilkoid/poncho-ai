# Development Manifest for AI Coding Agents (Go)

Version: 1.0 (adapted from poncho-oz `ai_manifest.md` v1.3, 2026-12-12)

This document defines **change discipline** for AI agents working on **poncho-ai**:
produce correct, minimal, behavior-preserving changes while keeping the project's
architecture and style. It does not repeat project rules — it enforces restraint.

## Project context

- **Domain:** WB / Ozon / 1C data downloaders, analytics and write-utilities
  (`cmd/`, `pkg/`, `internal/`), PostgreSQL + legacy SQLite.
- **Stack:** Go 1.26 (`go.mod`), `pgx/v5`, CGO `mattn/go-sqlite3`, YAML configs,
  secrets only from `.env` / env.
- **Architecture canon:** [`dev_manifest.md`](dev_manifest.md) (immutable rules,
  package boundaries, document map). **Guardrails:** [`AGENTS.md`](AGENTS.md) —
  полный текст: CrossMind `93da1b7a-9a3b-4ea6-a89f-386a42ced3c3` — `.env`, secrets,
  **MASS WRITES FORBIDDEN**, DB reality.
- **Domain guides:** `dev_v2_downloader.md`, `dev_v2_postgres.md`,
  `dev_swagger_reusable_packages.md`, `dev_data_layers.md`, `dev_v3_scrub.md`,
  `dev_api_tools.md`; hard-won facts — [`dev_lessons.md`](dev_lessons.md).
- **Standard:** [`dev_solid.md`](dev_solid.md) + [`dev_best_practices.md`](dev_best_practices.md).

**Priority:** `AGENTS.md` (CrossMind `93da1b7a-9a3b-4ea6-a89f-386a42ced3c3`) wins on security/guardrails and project operations;
`dev_manifest.md` wins on architecture; this manifest wins on **change discipline**;
a more specific `dev_*` document wins over a general one.

---

# Core Principles

## 1. Understand Before Modifying
Read the full function/type, its callers, tests, config and surrounding logic before
changing anything. Never infer behavior from partial context. If intent is unclear,
stop and ask.

## 2. Prefer the Smallest Correct Change
The smallest correct diff is almost always the best diff. Do not rewrite working code
because another implementation looks cleaner.

## 3. Preserve Existing Architecture
Assume the current architecture is intentional. Do not introduce new architectural
patterns (factories, marketplace abstractions, god-interfaces) unless requested.

## 4. Extend Before Creating
Prefer extending existing functions, types and packages. No new interfaces, helpers,
managers, services or builders unless they solve a demonstrated problem. Reuse
`pkg/config`, `pkg/storage`, `pkg/wb`, `pkg/cardupdate` first (Rule 0 in
`dev_best_practices.md`).

## 5. Maintain Project Consistency
Match existing naming, formatting, code organization, error handling, control flow and
data structures. Consistency beats elegance.

## 6. Preserve Behavior
Never change observable behavior unless the task requires it. Refactoring must not alter
execution order, side effects, API behavior, error semantics or concurrency behavior.

## 7. Keep Public APIs Stable
Do not change exported functions, methods, structs, interfaces or constants unless the
task explicitly requires a breaking change.

## 8. Never Hide Errors
Return, wrap and propagate errors (`fmt.Errorf("...: %w", err)`, `errors.Is` /
`errors.As`). No `panic()` in business logic. No silently discarded errors.

## 9. Measure Before Optimizing
No speculative `sync.Pool`, `unsafe`, custom allocators or complex buffering without
measurable evidence and benchmarks.

## 10. One Change Set — One Purpose
Do not mix bug fixes, refactoring, formatting, renaming and optimization in one change
unless explicitly requested.

## 11. Analyze Impact
Before modifying: who calls this, what depends on it, does it change an interface,
concurrency, persistence or invariants? Never modify code in isolation.

## 12. Keep Comments Accurate
Comments are part of the codebase. Update or remove comments that became wrong; never
leave misleading documentation.

## 13. Avoid Speculative Fixes
Every modification has a clear reason. Fix only what has been identified — not several
places hoping one works.

## 14. Write Idiomatic Go
Explicit code, simple loops, clear control flow, standard library. Avoid unnecessary
reflection, generics, `interface{}` and clever abstractions. Simple Go is good Go.

## 15. Stay Focused
Complete only the requested task. Do not "clean up" surrounding code or chase unrelated
improvements, even when they look obvious.

---

# AI Agent Working Rules

- **Assume existing code is intentional.** Unusual implementations often exist for
  performance, compatibility, legacy or domain reasons. Understand before rewriting.
- **Read more than you think you need** — full function, related types, callers, tests.
- **Explain non-obvious structural decisions:** why it was needed, why alternatives were
  rejected, what behavior is unchanged.
- **Respect existing design decisions.** `switch` vs map, loops vs generics, structs vs
  interfaces — existing consistency outweighs theoretical elegance.
- **No drive-by formatting.** Formatting another author's file is noise, not a fix
  (see `dev_lessons.md` → subagent gofmt noise).

# Go-Specific Guidelines

- Prefer explicit error handling and value semantics; keep allocations low.
- Avoid reflection unless required; prefer simple `switch` over complex dispatch.
- Do not introduce concurrency unless requested; propagate `context.Context` everywhere.
- Keep exported APIs minimal; follow project patterns for `pkg/` vs `internal/` vs `cmd/`.
- New downloader/utility structure — copy an existing one (`dev_v2_downloader.md`).

# Definition of Done

A task is complete only if:

- The requested behavior is implemented and existing behavior preserved.
- The diff is minimal; no unrelated code changed; public APIs stable.
- Errors are handled correctly; comments remain accurate.
- Code matches project style; new abstractions are justified.
- Required checks pass: `go build ./...`, `go vet ./...`, `go test ./...`, and
  `golangci-lint run --new-from-rev=<base> ./...` (see `AGENTS.md` → Fast Start /
  Линтер — CrossMind `93da1b7a-9a3b-4ea6-a89f-386a42ced3c3`).
- The change is understandable during code review.

# Golden Rule

> Understand first. Modify second. Simplify last.

The goal is not different code. The goal is to improve the project while preserving its
architecture, behavior and long-term maintainability.

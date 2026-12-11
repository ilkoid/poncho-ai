# AGENTS.md

## Fast Start (Verified)
- Go version is `1.26` (`go.mod`); SQLite uses `mattn/go-sqlite3` (CGO required). `modernc.org/sqlite` (pure-Go) is also a dependency, but the primary SQLite path is CGO `mattn`.
- No Makefile — all build/test is direct `go` / `npm` commands.
- Main runnable targets are utility entrypoints under `cmd/` (downloaders, analyzers, dashboards).
- Run full test suite: `go test ./...`
- Run focused WB adaptive limiter test: `go test ./pkg/wb/ -run TestAdaptiveRateLimit_ReducesOn429 -v`
- Build one utility fast: `go build ./cmd/data-analyzers/check-card-consistency/`
- Build all cmd utilities: `go build ./cmd/...`
- Lint before push (must match CI): `golangci-lint run --new-from-rev=HEAD^ ./...` — see "Линтер и проверки перед push Go-кода" below.

## Линтер и проверки перед push Go-кода
- Обязательный минимум перед push: `go build ./...`, `go vet ./...`, `go test ./...`; при изменении `go.mod`/`go.sum` — `go mod tidy -diff` (CI валит расхождение). В CI дополнительно `go test -race` и `govulncheck`.
- golangci-lint гоняется ЛОКАЛЬНО той же командой, что проверит CI (версия закреплена в `ci.yml` — v2.12.2, конфиг `.golangci.yml`):
  - изменения ещё не закоммичены: `golangci-lint run --new ./...`
  - после коммита, перед push: `golangci-lint run --new-from-rev=HEAD^ ./...`
  - при пуше ПАЧКИ коммитов CI проверяет весь диапазон пуша (`github.event.before`), поэтому локально — база до первого коммита пачки: `golangci-lint run --new-from-rev=<sha-до-пачки> ./...` (с `HEAD^` находки коммитов 1..N-1 не видны — проверено на кейсе O1/O2)
- Действует храповик (`issues.new-from-rev: HEAD^`): CI валит только находки в ИЗМЕНЁННЫХ строках. Исторический долг (~206 находок: errcheck 50, staticcheck 50, noctx 23, unused 19, exhaustive 16, …) CI не валит и массово не переписывается. Красный CI на push = пропущенный локальный lint (инцидент 09.12, run `6ca0153`: contextcheck×3, gosec G304, staticcheck SA4031×3).
- Форматирование проверяет `formatters.gofmt` внутри линтера; отдельный `gofmt -l .` покажет и исторические файлы — ориентироваться на изменённые. `//nolint` — только с именем линтера и причиной (`nolintlint`).

## Pipeline Commands That Matter
- Full WB refresh — РАЗДЕЛЁН (17.10) на ночной основной + дневной промо-блок на ОБЕИХ машинах:
  - Мак: fill-dims 02:30 → `download-all.sh` 03:00 (основной, ~50 мин: Catalog → Feedbacks → Sales & Revenue → Stock & Logistics → Catalog analytics (penalties/item-rating/whremains) + ANALYZE; суббота REINDEX) → `download-all-promo.sh` 05:30 через `run-download-all-promo-daily.sh` (campaigns, promotion, funnel-agg, funnel-csv, search-vis + ANALYZE, ~3ч20м)
  - VPS2: `download-all-v2.sh` 00:05 (основной, те же фазы) → `download-all-promo-v2.sh` 10:00 (тот же промо-набор; лог `download-all-promo-v2-*.log`, TG_TAG «promo», heartbeat-письмо)
  - Порядок фаз промо не менять: campaigns → promotion (зависимость: promotion читает campaign_products свежего campaigns) → funnel-agg → funnel-csv → search-vis
  - Слоты подобраны под 429-шторм внешних сервисов (купленные интеграции с нашим ключом, активны ~08:00–24:00): Мак 05:30 = тощая вселенная пар (после волн флипов авто-кампаний 02:30–02:45 и ~05:15) + спокойное окно аг-контентаналитикс; VPS2 10:00 = спокойнее аг-адверт днём
  - Lock-файлы: основной `.download-all.lock` (его читают fetch-fbs-acceptance и др.), промо `.download-all-promo.lock` (протухший >4ч удаляется)
  - Writes to: PostgreSQL (`wb_data_prod`); `bash download-all.sh [days]` — ручной запуск основного блока
- Daily VPS pipeline: `run-daily-analytics.sh`
  - Expects prebuilt binaries in `bin/`
  - Loads env from `.env`
  - Runs non-fatal `git pull` before downloads
  - Runs MA builder after downloads

## .env — канонический источник секретов
- Файл `/Users/ilkoid/dev/poncho-ai/.env` — **единственный** источник env-секретов проекта (`PG_PWD`, `WB_API_KEY`, `WB_API_CONTENT_KEY`, `WB_STAT`, `KEEPER_PWD`, …). В `.gitignore` (строки 5-6: `.env`, `.env.*`) — никогда не коммитить.
- **Формат (shell, не POSIX/docker):** `export VAR='значение'` — с `export` и в **одинарных** кавычках (одинарные критичны для `!`, `@`, `$`, которые встречаются в WB-ключах и паролях). В файле 26 переменных, все в этом формате, консистентно.
- **Загрузка в шелле / skill'е / psql / Go-утилите:** `set -a; source /Users/ilkoid/dev/poncho-ai/.env; set +a`. **Не полагаться на `~/.zshrc`** — он НЕ исполняется в `zsh -c` (non-interactive), там `PG_PWD` пуст, даже если в интерактивной сессии он есть.
- **Проверка наличия переменной (двойная!):** сначала `grep VAR .env` (в **файле**), потом `printenv VAR` (в **env**). Отрицательный результат `printenv` НЕ означает отсутствия переменной — она может быть просто не загружена в текущий env. Перед любым выводом «переменной нет» — проверь файл.
- **Пароль PG передаётся через `PGPASSWORD="$PG_PWD" psql ...`**, не аргументом команды — чтобы не светился в `ps`. Сам `.env` тоже не выводить в лог/чат (только ключи и длину значений).
- **Длинный SQL с кириллицей/`$$`:** клади в `/tmp/q.sql` через `cat > /tmp/q.sql <<'SQL' ... SQL` и вызывай `psql -f /tmp/q.sql`, а не `-c "..."` — `-c` ломается на тройном экранировании zsh + psql + SQL.

## Components Beyond the Go WB Utilities
The pipeline scripts above do NOT touch these — they are standalone tools introduced in recent commits. The scraper stack pairs a browser extension with a local Go collector.

### wbscraper snapshot push pipeline
- Library `pkg/wbscraper/` + CLI driver `cmd/data-downloaders/wb-scraper-collector/`. Runbooks: `inst.md` (quick) and `RUNBOOK.md` (long) in that dir.
- A loopback HTTP server (default `127.0.0.1:7780`). The **browser extension** makes the real storefront requests (anti-bot bypass); the server does NOT call the WB API itself. Endpoints: `GET /targets`, `POST /capture` (legacy v1), `POST /snapshot` (v2 push).
- `POST /snapshot` is **PostgreSQL-only** — the SQLite backend returns HTTP 501. `ReplaceSnapshot` does `DELETE WHERE snapshot_ts + INSERT`, so retries are idempotent.
- The `card.json` **decoder lives in the extension TS** (`extensions/poncho-wb-parser/src/decode/content.ts`), NOT in Go. The server persists exactly what the extension sends (`handleSnapshot` in `pkg/wbscraper/server.go`).
- PG schema is auto-created on startup: `search_queries` (DIMENSION, upsert by query text) + 11 append-only fact tables (`search_positions`, `vitrine_ads`, `competitor_cards`, …). Test DB only — `wb_data_test`, never prod `/var/db`.
- Flags: `--backend sqlite|postgres`, `--db` (SQLite path), `--pg-database`, `--generator static|llm`, `--addr`, `--mock`, `--dry-run`. Env: `PG_PWD`, `PGDATABASE`, `SQLITE_PATH`. `server.allowed_ips` is an IP allowlist (empty = allow all; safe only behind firewall/loopback).
- **Gotcha:** browser `query_id` (Dexie autoinc) ≠ server `query_id` (BIGSERIAL). The server re-resolves query text → server ID and remaps every fact row (`NoQuery`=0 → NULL) in `remapSnapshotQueryIDs`.

### Browser extension `poncho-wb-parser` (`extensions/poncho-wb-parser/`)
- Chrome **MV3**, TypeScript + Vite + `@crxjs/vite-plugin` + Dexie (IndexedDB) + xlsx. This is the only `package.json` in the repo.
- Build / test / typecheck:
  ```
  cd extensions/poncho-wb-parser
  npm install
  npm run build       # -> dist/, load unpacked in chrome://extensions (Dev mode)
  npm test            # vitest run
  npm run typecheck   # tsc --noEmit
  ```
- Older plain-JS `extensions/wb-scraper/` is MV3 too but has no build step — load `manifest.json` directly. Its IndexedDB name is `wb-scraper`; the v2 extension's is `poncho_wb_parser` (do not confuse them).
- The DB layer `src/db/` was previously **silently untracked** because `.gitignore` had an unanchored `db/` pattern; fixed to `/db/`. `PonchoDB` is at schema version 5.
- Data flow: `inject.ts (MAIN) →postMessage→ bridge (ISOLATED) → sw → offscreen → decode → db.bulkAdd`. The **offscreen document** is the long-lived MV3 context (service workers die ~30s idle) and owns DB writes.
- **Gotcha (build):** `vite.config.ts` MUST keep `sourcemap: false`. With maps on, `@crxjs` appends the IIFE wrapper close `})()` after the `//# sourceMappingURL=` comment on the same line → silent `SyntaxError: Unexpected end of input` → inject/bridge never run. `@crxjs` is conditionally disabled under vitest (`process.env.VITEST`).
- **Gotcha (dedup):** the `search_positions` dedup key MUST be `${query_id}|${region_dest}|${nm_id}|${page}`. The previous key omitted `query_id`+`region_dest`; since the `seen` set is shared across all queries in a snapshot, popular nms that re-ranked on the same page across similar constructor-generated queries collapsed to "first query only" in reports. Regression test: `tests/write.dedup.test.ts`.
- Optional push to the Go collector: only when `server_url` is configured in extension storage; a snapshot that can't ship stays in a persistent `pending_shipments` queue (deferred, not resolved — supports retroactive push).

## Config & Path Conventions
- Config loader expands env vars directly from YAML (`config.LoadYAML` + `os.ExpandEnv`), so `${VAR}` placeholders are first-class.
- Utility configs for full refresh live in `cmd/.configs/download-all/*.yaml`.
- Most utilities accept `--config` and default to `config.yaml`.
- `pkg/app/standalone.go` strict mode resolves config next to binary (not CWD), validates prompts dir, and fails fast if prompt files are missing.

## Architecture Guardrails (Do Not Break)
- Package boundaries are strict:
  - `pkg/` = reusable library code
  - `internal/` = app-specific logic
  - `cmd/` = entrypoint/orchestration
- Tool interface is immutable:
  - `Definition() ToolDefinition`
  - `Execute(ctx, argsJSON string) (string, error)`
- Tools must be registered through `Registry.Register()` (not called directly).
- LLM-dependent business logic should depend on `llm.Provider`, not provider SDKs directly.
- Prefer error returns over panic in business flow.

## PostgreSQL Data Layers (RAW / ANALYTICAL / RECOMMENDATION)
Data in PostgreSQL is organized into three layers, closed by an action-loop back to the marketplace:

```
API (WB / Ozon / 1C) → [downloaders in pkg/<domain>/] → RAW (schema public)
   → aggregation/derivation → ANALYTICAL (schema analytical.)
   → parametrize (quantitative/qualitative) → RECOMMENDATION (schema recommendation.)
   → tools: pkg/cardupdate, cmd/fix-utilities/ → WB API (mutation)
```

- **RAW** (raw): data as-is from API, no business logic. Lives in schema `public` (~70 tables, 29 downloaders: `cards`, `orders`, `operational_sales`, `sales`, `feedbacks`, `campaigns`, `onec_goods`, `fsa_certificates` (ФСА-проверки сертификатов, append-only, пишет validate-certificates), …). Raw downloaders write unqualified names → `public` → works via default `search_path`. **No migration of existing raw tables.**
- **ANALYTICAL**: derivatives from raw, focused on one business question (SKU funnel, MA-28, ABC-ranking, price gaps). Schema `analytical.`, names qualified in SQL: `INSERT INTO analytical.ma_sku_daily ...`. Today this layer is **fragmented in scattered SQLite** (`bi.db`, `category-sales.db`); in PG exists exactly one view — `analytical.certificate_validity` (verdict/days_remaining сертификатов на лету поверх `public.fsa_certificates` + `onec_goods`; в wb_data_test с 2026-09-24, в wb_data_prod — после первого прогона; создаётся `initFSASchema` из `pkg/storage/postgres/fsa_schema.go`) — остальное migration target.
- **RECOMMENDATION**: concrete parameters for action (price, bid, status). Schema `recommendation.`. Every recommendation table MUST have a `status` (`pending` → `applied` / `rejected`) + audit (`created_at`, `applied_at`, `wb_response`). Today almost greenfield; prototype is `card_analysis` in `cmd/data-analyzers/check-card-consistency/`.
- **Action-loop:** `recommendation (status=pending)` → `--dry-run` (show payload) → `--stage` (write staging table) → `--apply` (call WB API) → `status=applied + wb_response + audit`. The `--stage`/`--apply`/`--dry-run` pattern already works in `cmd/fix-utilities/`.
- **Carrier choice:** write data / have `status`-lifecycle → **table**; light join projection, always fresh → **view**; heavy aggregation over millions of raw rows, read often, periodic refresh → **materialized view** (needs unique index for `REFRESH ... CONCURRENTLY`; standard PG cannot do incremental refresh — so huge growing tables stay as aggregate tables updated by the downloader, e.g. `ma_sku_daily` is a table, not a matview).
- **Hybrid schema (adopted 2026-07-11):** RAW stays in `public` (no `raw.` migration — ~70 tables × editing `*_schema.go`/repos is too risky). New analytical/recommendation tables go in `analytical.` / `recommendation.`. `search_path` is NOT touched globally. When mature: `GRANT SELECT ON ALL TABLES IN SCHEMA analytical, recommendation TO <role>;`.
- **Conventions:** (1) analytical/recommendation tables ONLY in schemas `analytical.`/`recommendation.`; (2) qualify the name `schema.table` for analytical/recommendation; (3) **no name prefixes** (`raw_`/`an_`/`rec_`) — the layer is set by schema; (4) same table names in different schemas are allowed (`public.cards`, `analytical.cards`); (5) every recommendation table has `status` + audit.
- **Cross-layer query** — the main payoff: an AI agent reads all layers with one SELECT:
  ```sql
  SELECT c.vendor_code, a.ma_28d, r.suggested AS rec_price, r.reason, r.status
  FROM public.cards c
  JOIN analytical.ma_sku_daily a USING (nm_id)
  LEFT JOIN recommendation.price_suggestion r USING (nm_id)
  WHERE a.ma_28d > 0;
  ```
- **Reuse `pkg/cardupdate`** for any recommendation-applier: `LoadFullCard(nmID)` → mutate target field → `ToUpdateItem()` → `ApplyBatch(client, items, buildFn)` (PG backend `pkg/cardupdate/pg.go`, entry `pkg/cardupdate/cardupdate.go`). **ANTI-PATTERN:** reinventing apply inline (current sin: `cmd/data-analyzers/check-card-consistency/` reimplements build/apply — do not repeat).
- **Gap (north-star, not implemented):** only `UpdateCards` is connected from WB-mutations. No price/bid/campaign-status mutations exist in code. All agent-tools in `pkg/tools/std/` are read-only. Future write-tools (`change_price`, `set_bid`, `pause_campaign`) go through the Tool-interface (`Definition()` + `Execute(ctx, argsJSON)`).
- **Gotcha:** schema `analytical` создаётся первым запуском `validate-certificates` (`initFSASchema` — каждый DDL отдельным `Exec`); в wb_data_prod — после первого prod-прогона. Schema `recommendation` всё ещё не создана — появится при первой recommendation-миграции. Права read-only на `analytical` выдаются тем же `initFSASchema`: роли из env `ANALYTICAL_RO_ROLES` (default `mcp_ro`; отсутствующие в pg_roles пропускаются; пустое значение = гранты off) получают `USAGE` + `SELECT` + default-права на будущие объекты. `mcp_ro` видит view `analytical.certificate_validity` (wb_data_test — проверено 2026-09-24; запись в RAW-таблицу роли по-прежнему запрещена).
- Full layer model, TABLE-vs-VIEW-vs-MATVIEW decision rule, and footing-vs-gap map → `dev_data_layers.md`. **On data-layer / materialized-view questions it OVERRIDES `dev_v2_postgres.md`.**

## V2 Downloader — Dual-Backend Storage (SQLite + PostgreSQL)
Each domain gets its own focused Writer-interface; the CLI selects the backend via config. PostgreSQL grows one domain at a time — no god-object repository.

```
pkg/<domain>/ (types.go: Source + Writer + Downloader + Run())
   ├─ pkg/storage/sqlite/    → SQLite<Domain>Repo      (compile-time assertion)
   └─ pkg/storage/postgres/  → Pg<Domain>Repo           (compile-time assertion)
cmd/.../download-<domain>-v2/ → flags → config → switch backend → DI → Run
```

- **ISP per domain:** each Writer contains ONLY methods actually called in `Downloader.Run()` (2-7 methods: e.g. `cards.CardsWriter` = `SaveCards` + `CountCards`). Never a god-object with 30 methods.
- **Compile-time assertions on BOTH adapters:**
  ```go
  var _ cards.CardsWriter = (*SQLiteSalesRepository)(nil)
  var _ cards.CardsWriter = (*PgCardsRepo)(nil)
  ```
- **Backend selection:** CLI creates the concrete Writer via `switch cfg.Backend` (case `"postgres"` / default `"sqlite"`). **No BackendFactory** — factory = god-interface violating ISP; the CLI knows which Writer it needs, so it creates it directly.
- **Config:** `V2StorageConfig` in `pkg/config/pgconfig.go`. `GetEffectiveDSN()`: non-empty `pg_dsn` used as-is; else `BuildPgDSN()` from `PGHOST` (|| `localhost`), `PGPORT` (|| `5432`), `PGUSER` (|| `postgres`), `os.Getenv(pg_password_env)`, `pg_database`.
- **pgxpool** (`github.com/jackc/pgx/v5/pgxpool`) — native PG driver, NOT `database/sql` + `lib/pq`. Dual-backend error warning: `sql.ErrNoRows` (SQLite) and `pgx.ErrNoRows` (PG) are different types — use `errors.Is()`.
- **DiscardWriter for `--mock`** — `--mock` NEVER writes to DB. New domains MUST define `DiscardWriter` in `pkg/<domain>/mock.go` and wire `writer = &domain.DiscardWriter{}` when `*mockMode`. Legacy tech debt: `cards` and `sales` v2 still open the DB in `--mock` (they predate DiscardWriter).
- **No `fmt.Printf` in `pkg/<domain>/`** — use `dllog` (`dllog.PrintHeader()`, `dllog.Progress()`, `dllog.Done()`), one line per page.
- **YAGNI for light domains:** cards/stocks/prices (~30k records, 3-5 min) — full reload, `ON CONFLICT` upsert, no cursor/resume. Resume justified only for sales (millions, hours). Hard-won lesson: cursor persistence for cards added ~100 lines AND caused loss of 391 cards on `--resume`.
- Step-by-step migration (file layout, SQL cheat sheet, checklist) → `dev_v2_postgres.md`. **On PG-specific questions it OVERRIDES `dev_v2_downloader.md`.**

## WB API Swagger (LOCAL — read first, do NOT google)
- **The full official WB OpenAPI spec is checked into the repo at `docs/wb_api_swagger/`** (13 YAML files, split per domain). Before querying the web (`dev.wildberries.ru`, GitHub mirrors, web search) for any WB API question — field semantics, endpoint params, response schema, rate limits, error codes — **grep the local YAML first**. The web portal is behind anti-bot and often returns a challenge page instead of JSON; community mirrors drift and miss fields. Local is authoritative and offline.
- **Spec refresh is automated:** `bash download-api-specs.sh` (or `go run ./cmd/data-downloaders/download-api-specs`) refetches the 13 WB YAMLs over plain HTTP and captures the Ozon spec (`docs/ozon_api_swagger/ozon_api.json`, mirrored into `../poncho-oz/docs/ozon_api_swagger/`) via a real Edge window (CDP — docs.ozon.ru has no public spec URL and sits behind its own anti-bot). The utility only updates files and prints a report; **git commit is manual** (`docs(swagger): автообновление спек WB и Ozon (<date>)`).
- **Search by endpoint path**, e.g. `grep -n "supplier/orders" docs/wb_api_swagger/*.yaml`. File map (by domain):
  - `02-items.yaml` — cards / content (карточки товаров, характеристики)
  - `03-orders-fbs.yaml`, `04-orders-dbw.yaml`, `05-orders-dbs.yaml`, `06-in-store-pickup.yaml`, `07-orders-fbw.yaml` — fulfillment orders (FBS/DBW/DBS/PVZ/FBW)
  - `08-promotion.yaml` — advertising / promotion-v2 / search funnel
  - `09-communications.yaml` — feedbacks / questions
  - `10-rates.yaml` — tariffs / box dimensions
  - `11-analytics.yaml` — analytics (sales funnel, search visibility, ABC)
  - `12-reports.yaml` — **Statistics API**: `/api/v1/supplier/orders` (Заказы), `/api/v1/supplier/sales` (Продажи), excise reports. This is the canonical source for `orders`/`sales`/`operational_sales` table semantics.
  - `13-finances.yaml` — financial reports, supplier invoices
- **Field-semantics examples (verified against these files, not memory):**
  - `orders` table (endpoint `/api/v1/supplier/orders`, `12-reports.yaml`): `12-reports.yaml:66` states *«1 строка = 1 заказ = 1 сборочное задание = 1 единица товара»*, `srid` identifies the single unit. Field `gNumber` (`12-reports.yaml:2340`) = *«ID корзины покупателя. Заказы одной транзакции будут иметь одинаковый `gNumber`»* — despite the word «корзина», in this endpoint it groups **already-placed transactions** (the same `orderUid`/«ID группы сборочных заданий» concept from `04-orders-dbw.yaml:2220` and `13-finances.yaml:1649`). `OrdersItem` has NO `quantity` field — unit = row.
  - When unsure whether a row is a unit, a line, or a customer order: find the endpoint's `description:` line and the field's `description:` line in YAML — WB's own wording settles it. Do not infer from Go struct names.
- **Verification habit:** cite `file:line` from the local YAML when making a claim about WB semantics. Prefer this over `WebSearch`/`WebFetch` for anything present in `docs/wb_api_swagger/`. Use web only for endpoints/fields not in the local set (recently added API surface).

## WB Client / Downloader Gotchas
- `wb.NewFromConfig(...)` creates client defaults but per-tool adaptive limiter behavior depends on explicit `SetRateLimit(toolID, ...)`.
- `toolID` must match between limiter setup and request path usage; mismatches create separate limiter state.
- Analytics/search endpoints are configured around strict low limits (notably 3 req/min for funnel/search visibility related flows); keep this in mind when changing batch/concurrency.
- promotion-v2 rate limits: конфиги `download-all` (`cmd/.configs/download-all/download-wb-promotion-v2.yaml`, `-PG.yaml`, `-smoke-PG.yaml`) выровнены РОВНО на сваггер (16.10): list/get-minus 5 req/sec (300/min), **get-bids 5 req/sec (300/min, burst 10)** — ключевое `normquery_bids`; stats 10/min (ключ `normquery_stats`). Спека 12.10: get-bids снова 5/сек (08-promotion.yaml:2521-2526) — прежнее «2/сек ужесточение 11.10» устарело. Ретраи 429 — `wb.retry_attempts: 10` + `wb.retry_epsilon_ms: 110` (паритет с funnel-agg, см. память rate-limit-retry-scheme). Не считать, что в конфиге стоит сваггеровское значение — сверять и документировать оба. `download-wb-promotion-v2/main.go` зовёт `client.SetRateLimit(...)` под каждый toolID — ToolID должен совпадать (см. ToolID-mismatch ниже).

## fix-utilities (`cmd/fix-utilities/`)
Point-fix tools that POST to `POST /content/v2/cards/update` (e.g. `fix-certificates`, `fix-card-fields`, plus siblings like `fix-card-dimensions`, `fix-fill-material-upper`, `fix-penalties-dims`, `fix-scrub-substring`). **Only the user runs `--apply`.**
- All use **Smart Merge**: keep every existing characteristic, replace only the target ones, always re-include `brand`/`title`/`description`/`dimensions`/`sizes`. This is mandatory because WB fully overwrites the card (see the "передавать ВСЕ ПОЛЯ" gotcha below).
- Common flags: `--stage`, `--dry-run`, `--diff`, `--apply`, `--check`. `fix-certificates` also has `--reconcile` and `--date DD.MM.YYYY`; `fix-card-fields` has `--list-chars <subject_id>`. Each fixer writes its own staging table (`fix_certificates_staging`, `fix_card_fields_staging`).
- **kizMarked (актуализация 12.10):** WB **возвращает** `kizMarked` в `/content/v2/get/cards/list` (nullable:false). Даунлоадер cards парсит и пишет `cards.kiz_marked` (0/1); регрессия закрыта тестом `TestSaveCards_KizMarkedRoundTrip`. `*bool` в `cardupdate` остаётся как 3-value: NULL = строка не перезакачана после фикса → поле опускается → WB применит default false. Правило: перед любым card-`--apply` кеш карточек свежий (гард `max_snapshot_age_hours` в fix-card-dimensions-v1.5). Regression tests: `fix-card-fields/stage_test.go` (`TestKizMarkedPayloadSerialization`), `fix-certificates/apply_test.go`, `pkg/storage/sqlite/cards_test.go`. Memory token: `cardupdate_kizmarked_gap` (истор.).
- **documents gotcha (спека 2026-10-11, load-bearing):** `POST /content/v2/cards/update` **перезаписывает объект `documents` (разрешительные документы: сертификаты/декларации) целиком** — «Передавайте данные всех документов, которые должны остаться, включая без изменений». WB генерирует документы из сертификатных характеристик (type 1/2 привязаны к charcID 15001135-38) и проверяет асинхронно (до 3 дней). Решение (12.10): загрузчик cards пишет `card_documents` + `cards.exclude_documents`; `cardupdate.ToUpdateItem` round-trip'ит документы с их `id` = «без изменений», повторная проверка не запускается. Все фик-утилиты получают это автоматически через общий payload. `excludeDocuments:true` — НЕ предохранитель: это подтверждение «документы не требуются», затирает documents.
- **Audit wrapper:** root `audit-certificates.sh` + `cmd/fix-utilities/fix-certificates/audit-config.yaml`. It refreshes `cards`/`card_characteristics` + `onec_goods` into `/var/db/wbscraper.db`, runs `--reconcile` + `--stage` (NEVER `--apply`), and dumps `.diff`/`.csv` to `/tmp/audit-certificates-<stamp>/`. `--apply` stays manual via narrow `audit-config.yaml` scope. Env needed: `WB_API_CONTENT_KEY`, `ONEC_API_URL`, `ONEC_PIM_URL`, and (`WB_API_ANALYTICS_AND_PROMO_KEY` OR `WB_API_KEY`). The config blocklists `protected_char_ids` (ТНВЭД/ИКПУ/…) and uses `trash_filter` to exclude "basket" cards — a basket nmId in a batch fails the whole batch with HTTP 400.
- **`ilkoid/cards.yaml`** note: `wb.api_key: "WB_API_CONTENT_KEY"` there is a literal string, but the real resolution key is `cards.api_key_env`. Priority: configured `api_key_env` > `WB_API_KEY` > config value. It feeds the penalties-dims fixer's isolated `fixer.db` (NOT prod `/var/db`); `db_path` is overridden by `ilkoid.sh --db`.

## Development Guides (by scenario)

Full map with priorities → `dev_manifest.md` → "Карта документов разработчика".

| Scenario | Document |
|----------|----------|
| General Go, code review | `dev_solid.md` |
| Project architecture (immutable) | `dev_manifest.md` |
| Code placement, patterns | `dev_best_practices.md` |
| WB API write-utilities, sandboxes | `dev_swagger_reusable_packages.md` |
| Downloader migration v1→v2 | `dev_v2_downloader.md` + `dev_v2_postgres.md` |
| PG data layers, materialized views | `dev_data_layers.md` |
| Card scrubbing (v3) | `dev_v3_scrub.md` |
| API tools (internal tool definitions) | `dev_api_tools.md` |
| Ozon integration (reference + roadmap) | `CLAUDE.md` (Ozon API Swagger Docs, env) + `dev_manifest.md` (Multi-Marketplace: Ozon) |

Rule: more specific document overrides more general.

## Secrets: жёсткий запрет хардкода (token: `secrets_no_hardcode`)

**ХАРДКОД СЕКРЕТОВ ЗАПРЕЩЁН — В КОДЕ, СКРИПТАХ, КОНФИГАХ, АРГУМЕНТАХ КОМАНДНОЙ СТРОКИ.** Никаких паролей, API-ключей и токенов: никогда, не «временно», не «локально», не в комментариях, не в аргументах вызовов. Это правило уровня «MASS WRITES FORBIDDEN» — нарушение требует ротации секрета у владельца.

Единственные допустимые места для секретов:
- `.env` в корне проекта — канонический источник (см. секцию выше), формат `export VAR='...'`;
- окружение машины (`~/.bashrc`, systemd `Environment=`, env демона) — когда `.env` недоступен;
- в коде/скриптах/конфигах — только чтение из env (`"$SMTP_PASSWORD"`, `${PG_PWD}`) или YAML-плейсхолдеры `${VAR}` (как в `cmd/ops-notify/mail-notify/config.yaml`).

Запрещено конкретно:
- передавать секрет аргументом команды (`./run.sh real СЕКРЕТ`) — аргументы видны всем в `ps aux`; env (`/proc/PID/environ`) виден только owner/root — потому env допустим, аргументы нет;
- писать значение в трекаемый/локальный файл «на время»;
- вставлять реальные значения секретов в чаты и AI-сессии (в т.ч. «для проверки»/диагностики).

Инцидент-прецедент (2026-09, `run-readiness-cron.sh:33`): агент захардкодил SMTP-пароль в аргументе вызова; пароль прошёл через три AI-сессии → принудительная ротация у сисадминов. Правка скрипта дыру НЕ закрыла — только ротация. Памятка: **если секрет покинул `.env`/env — он скомпрометирован; сообщить пользователю для ротации немедленно**, удаление из кода/лога после факта remediation-ом не считается. Подозрение на засвет в чате/сессии — проверять `grep -rn` по репо (в git он не должен встречаться вовсе), но logs/сессии не откатываются — только ротация.

## WB API Safety

**MASS WRITES TO WB API ARE FORBIDDEN.** Never generate or execute code that performs bulk updates via WB Content API or any write endpoint. Only the user may run write operations manually. For write-utility development see `dev_swagger_reusable_packages.md`.

## DB Reality Check Before Writes
- Scripted downloader target DB is usually `/var/db/wb-sales.db`.
- Some analyzers use other DBs (example: `cmd/data-analyzers/check-card-consistency/config.yaml` points to `/mnt/d/db/card-analysis.db`).
- **PG-first for new work:** new marketplace downloaders (Ozon) target PostgreSQL only — SQLite is out of scope. WB keeps dual-backend historically. New analytical/recommendation repositories live in `pkg/storage/postgres/`.
- Before running write operations, confirm the exact DB path / `pg_database` DSN in the utility config being used.

## Процесс реализации — маршрут через субагентов (норма 09.12.2026)

Координатор **координирует**, а не пишет всё сам. Норма появилась после разбора
этапа O1 Ozon-ветки MPStats: код был написан и «проверен» одной и той же
сессией, независимого ревью не было.

Порядок:

1. **Разведка** — api-scout (живые curl-пробы + сверка со спекой; спека не
   истина, был лимит-дрейф). Координатор сам — если проб ≤3 и они точечные.
2. **План** — `EnterPlanMode`, утверждение владельца. План обязан содержать:
   что меняем, что НЕ трогаем, альтернативы, риски, способ проверки.
3. **Код** — субагент `code-builder` (новые файлы `pkg/<domain>/`,
   storage-адаптеры, CLI, схема).
4. **Аудит кода** — субагент `code-auditor` по диффу. **Автор ≠ аудитор.** Плюс
   скилл `downloader-audit` для загрузчиков перед живым прогоном.
5. **Аудит прогона** — субагент `run-auditor` после живого прогона: легли ли
   данные, сходятся ли инварианты, свежи ли аналитические таблицы (методичка
   `run-audit`). Это проверка данных, а не кода: `code-auditor` её не заменяет.
6. **Финал** — `repo-gardener` перед коммитом.

**Стартовая карточка обязательна** (норма 11.12): координатор запускает
субагента одним промптом с полями — репо/ветка, канон-файлы, задача и
границы, команды проверок, периметр и бюджет, абсолютные пути отчёта/журнала,
project/topic kb, разрешение на живые пробы. Субагент без карточки возвращает
отказ (fail-fast в персонах). Шаблон и дисциплина координатора (досылки — только
ADDENDUM после отчёта; «вернулся» = финальный отчёт) — в `~/.zcode/AGENTS.md`
§ «Субагенты: стартовая карточка и дисциплина координатора». Origin: билдер
создал журнал в выдуманном пути, потому что старт не задал путь.

**Прямые исключения** (координатор делает сам): правка ≤1 файла, тесты, доки,
README, shell-раннеры, ops-скрипты, память/журнал.

**Гейт:** перед первым `Write` в `pkg/<новый домен>/` — либо вызов
`code-builder`, либо явная строка в плане «почему делаю сам».
Сам себе «зелено» не ставить: собственные прогоны — это проверка поведения,
а не независимый аудит кода.

## Semantic Audit — журнал kb и субагент-ревьюер (норма обновлена 04.12.2026)

Планы реализации, затрагивающие бизнес-показатели (продажи, заказы, остатки,
возвраты, деньги), проходят семантический аудит до кода.

Конвенция (синхронная — ревьюер порождается координатором; будильник kb-wake
НЕ используется с 03.12):

1. Рабочая сессия пишет в журнал **только `kb_say`-заметки** (kind=note, без
   обязательств; сервер `mcp__kb__*`, агентская идентичность): план на ревью —
   say-заметкой в тред `project=poncho-ai, topic=business-logic` (тело = путь
   к `.zcode/plans/plan-sess_*.md` + резюме). **`kb_ask` не используется
   вообще** — ни kind=question, ни verdict, ни resolution (норма 04.12);
   треды закрывает владелец журнала вручную.
2. До публикации — self-check по скиллу `semantic-audit` (чек-лист SA-1..SA-10):
   сомнительные пункты перечислить в заметке явно.
3. Ревью выполняет **субагент от координатора сессии, где задача инициирована**
   (general-purpose в роли analyst): методичка — скилл `semantic-audit`;
   заземление — MCP `pg-readonly-test`/`pg-readonly` (psql через Bash — нет) и
   `docs/wb_api_swagger/` (для MPStats — `docs/mpstats_api/`); живые пересчёты
   цифр автора, не верить на слово. Находки субагент тоже пишет `kb_say`
   (kind=note) в тот же тред; итог — текстом координатору.
4. Автор принимает находки (правит план / уточняет) и фиксирует итог
   say-заметкой в тот же тред.
5. Отдельная сессия-аналитик (токен `kb-analyst`, workspace-конфиг
   `.zcode/config.json`) сохраняется, но вручную её будить больше не нужно;
   пишет она в журнал только через инструменты `kb-analyst` (идентичность =
   токен).

Вопросы по Go/TS-коду — по-прежнему роли `expert` (топики `impl-go`/`impl-ts`).

## Gotchas
- ToolID mismatch (`SetRateLimit("tool_A")` + `Get("tool_B")`) creates separate limiter with no adaptive state
- Analytics v3 API: **3 req/min** — most restrictive endpoint (shared with Seller Analytics v2 search-report)
- `client.IsDemoKey()` returns true for `demo_key`, enables mock responses
- API keys are separate: `WB_API_KEY` (content/analytics/ad; также fallback для finance endpoint при 401 "token scope not allowed"), `WB_API_FEEDBACK_KEY` (feedbacks), `WB_STAT` (statistics: orders/opsales), WB_API_CONTENT_KEY (только контент)
- Seller Analytics v2 (`seller-analytics-api.wildberries.ru`): search-report endpoints, 3 req/min
- Promotion V2 normquery: stats **10 req/min**; list/get-minus 5 req/sec; get-bids **5 req/sec** (спека 12.10; «2/сек ужесточение 11.10» устарело — отдельный конфиг-ключ `normquery_bids`, стоит 300/min burst 10)
- Advert details v3 (с 03.12): toolID `get_advert_details_v3`, 5 req/sec burst 5, режим `advertIds` ≤50 за вызов (батчинг в доменах); курсор v3 НЕ используем — его зашитый фильтр статусов пропускает status=8; переключатель `adverts_version: v3|v2` (rollback без redeploy), v2-путь удалить после стабилизации; ставки: `bids[{type,value}]` копейки, combined → ОБА поля v2-формы
- Date columns in `sales` table use `_dt` suffix: `order_dt`, `sale_dt`, `rr_dt` (not `sale_date`)
- год выпуска (производства) товара определяется по 2 и 3 символам в артикуле продавца, например: 12345678 -> 2023 год
- в API WB при обновлении карточки товара при записи нужно передавать ВСЕ ПОЛЯ! Иначе, которые не передал, они обнулятся. Это критический момент для любых проверок утилит!
- Поле season в onec_goods — более надёжный фильтр для школьного ассортимента, чем collection
- **PG IDs:** `BIGINT` for all WB IDs (`nm_id`, `imt_id`, `shk_id`, `subject_id`) — int4 max ~2.1B, WB identifiers exceed it. `INTEGER` only for bounded values (rating 1-5).
- **PG booleans:** native `BOOLEAN`, not `INTEGER`. A `boolToInt()` helper is SQLite-only and breaks the PG adapter; pass the `bool`/`*bool` straight to `tx.Exec`.
- **PG expression/partial indexes:** `pgx.Exec()` does NOT parse `CASE`/`WHERE` inside a multi-statement block → put each such `CREATE INDEX` in its own `Exec()`. Expression indexes need **double parentheses**: `ON t((CASE...END))` (SQLite accepts both, PG only double).
- **PG aggregates:** `MAX`/`MIN`/`SUM` over an empty table return `NULL` (NOT `ErrNoRows`) → scan into pointer types (`*string`/`*int`), else panic.
- **PG ErrNoRows:** `pgx.ErrNoRows` (PG) and `sql.ErrNoRows` (SQLite) are different types — check with `errors.Is()`.
- **PG UPSERT:** `INSERT OR REPLACE INTO` → `INSERT INTO ... ON CONFLICT (...) DO UPDATE SET col = EXCLUDED.col`. Chunk 500 records per transaction.
- **Test DBs:** ALWAYS `--db /tmp/test-<domain>.db` in test commands, NEVER `/var/db/`.
- **Локальная правка ZCode client bundle (read-only `psql`/libpq в plan mode):** на этой машине `/Applications/ZCode.app/Contents/Resources/glm/zcode.cjs` пропатчен — `psql`/`pg_config`/`pg_isready` + `PG*` env добавлены в read-only allowlist бандла, чтобы plan mode пропускал read-only SQL-пробы. **Не в git** (машинно-специфично). Скрипт re-apply + док: `~/dev/zcode-tweaks/` (`patch-zcode-cjs.py`, `ZCODE_TWEAKS.md`). После обновления ZCode (оно перезаписывает бандл): `python3 ~/dev/zcode-tweaks/patch-zcode-cjs.py --check` (exit 0=ок, 2=`--apply`, 3=ручной ревуй). Не SQL-файрвол — дисциплина read-only на совести вызывающего. Альтернатива, переживающая обновления: MCP readonly-psql.
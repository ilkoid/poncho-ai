# AGENTS.md — конвенции и guardrails poncho-ai

Краткая выжимка: guardrails, границы архитектуры, указатели. Полные правила — в
тематических доках; факты, оплаченные инцидентами, — [`dev_lessons.md`](dev_lessons.md).

**Приоритет:** этот файл (безопасность/операции) → [`ai_manifest.md`](ai_manifest.md)
(дисциплина изменений) → [`dev_manifest.md`](dev_manifest.md) (архитектура, immutable) →
профильный `dev_*.md` → `dev_lessons.md`. Специфичный документ побеждает общий.

## Fast Start (Verified)

- Go `1.26`; SQLite — CGO `mattn/go-sqlite3`; Makefile нет, только `go`/`npm`.
- `go test ./...`; пакет: `go test ./pkg/wb/ -v`; тест:
  `go test ./pkg/wb/ -run TestAdaptiveRateLimit_ReducesOn429 -v`;
  сборка: `go build ./cmd/data-analyzers/check-card-consistency/`, все — `go build ./cmd/...`.
- **Перед push:** `go build ./...`, `go vet ./...`, `go test ./...`; при изменении
  `go.mod`/`go.sum` — `go mod tidy -diff`.
- Линтер — как CI (v2.12.2, `.golangci.yml`): до коммита `golangci-lint run --new ./...`;
  после — `--new-from-rev=HEAD^`; при пачке коммитов — база до первого (`--new-from-rev=<sha>`).
  Храповик: CI валит только изменённые строки; исторический долг (~206) не переписывать.
  `//nolint` — только с именем линтера и причиной. Красный CI = пропущенный локальный lint.

## Архитектура (Do Not Break)

- `pkg/` — reusable library, `internal/` — app-specific, `cmd/` — entrypoints;
  `pkg/` не импортирует `internal/`.
- Tool interface immutable: `Definition() ToolDefinition` +
  `Execute(ctx, argsJSON string) (string, error)`; регистрация только через
  `Registry.Register()`; LLM — через `llm.Provider`; no `panic()` в бизнес-логике.
- Конфиг — YAML рядом с утилитой + env-override; никаких хардкодов эндпоинтов,
  лимитов и путей.
- **PG-first для нового:** Ozon-загрузчики — только PostgreSQL; WB держит dual-backend
  исторически. Домены — ISP-`Writer` (2–7 методов), compile-time assertions на оба
  адаптера, `DiscardWriter` для `--mock`, без `BackendFactory` (`dev_v2_downloader.md`,
  на PG-вопросы — `dev_v2_postgres.md`).
- Recommendation-applier переиспользует `pkg/cardupdate`
  (`LoadFullCard` → `ToUpdateItem` → `ApplyBatch`); переизобретать apply — антипаттерн.
- Куда класть код — `dev_best_practices.md`; SOLID/Go — `dev_solid.md`.

## Пайплайн (операционный канон)

- **Мак:** `fill-dims` 02:30 → `download-all.sh` 03:00 (основной, ~50 мин) →
  `download-all-promo.sh` 05:30 (`run-download-all-promo-daily.sh`, ~3 ч 20 м).
- **VPS2:** `download-all-v2.sh` 00:05 → `download-all-promo-v2.sh` 10:00.
- **Порядок фаз промо не менять:** campaigns → promotion → funnel-agg → funnel-csv → search-vis.
- Слоты подобраны под 429-шторм внешних сервисов (активны ~08:00–24:00).
- Локи: `.download-all.lock`, `.download-all-promo.lock` (протухший >4 ч удаляется).
- Writes — в `wb_data_prod`; ручной запуск: `bash download-all.sh [days]`.
- **crontab:** бэкап и полный пересбор (гэтчи — `dev_lessons.md` §8).

## `.env` — канонический источник секретов (guardrail)

- `/Users/ilkoid/dev/poncho-ai/.env` — **единственный** источник env-секретов; в
  `.gitignore`, не коммитить. Формат: `export VAR='значение'` (одинарные кавычки
  критичны для `!`, `@`, `$`).
- Загрузка: `set -a; source /Users/ilkoid/dev/poncho-ai/.env; set +a`. **Не полагаться
  на `~/.zshrc`** — в `zsh -c` он не исполняется.
- Проверка двойная: `grep VAR .env` (в файле) → `printenv VAR` (в env). Отрицательный
  `printenv` не значит, что переменной нет.
- Чтение без засвета: `.env` бывает и `export VAR='…'`, и `VAR='…'` — grep по имени
  **без якоря `^export`**; маска `sed -E 's/=.*/=<скрыт>/'`; сам `.env` не выводить.
- PG-пароль: `PGPASSWORD="$PG_PWD" psql ...`, не аргументом. Длинный SQL — в
  `/tmp/q.sql` → `psql -f`, не `-c`.

## Secrets: жёсткий запрет хардкода (token: `secrets_no_hardcode`)

**ХАРДКОД СЕКРЕТОВ ЗАПРЕЩЁН — В КОДЕ, СКРИПТАХ, КОНФИГАХ, АРГУМЕНТАХ КОМАНДНОЙ СТРОКИ.**
Никаких паролей, API-ключей и токенов: никогда, не «временно», не «локально», не в
комментариях, не в аргументах вызовов. Нарушение = ротация секрета у владельца.

Допустимые места: `.env` в корне; окружение машины (`~/.bashrc`, systemd `Environment=`);
в коде/скриптах — только чтение из env (`"$SMTP_PASSWORD"`) или YAML-плейсхолдеры `${VAR}`.

Запрещено: секрет аргументом (`./run.sh real СЕКРЕТ` — виден в `ps aux`); в трекаемый
файл «на время»; в чаты и AI-сессии (в т.ч. «для проверки»). Прецедент 2026-09:
SMTP-пароль в аргументе прошёл через три сессии → ротация; правка скрипта дыру не
закрыла. **Секрет покинул `.env`/env — скомпрометирован: немедленная ротация у владельца.**

## WB API Safety (guardrail)

**MASS WRITES TO WB API ARE FORBIDDEN.** Never generate or execute code that performs
bulk updates via WB Content API or any write endpoint. Only the user may run write
operations manually. `POST /content/v2/cards/update` перезаписывает карточку целиком —
неверный payload уничтожает данные. Write-утилиты — `dev_swagger_reusable_packages.md`;
`--apply` запускает только пользователь.

## DB Reality Check Before Writes (guardrail)

- `/var/db` (`wb-sales.db`, `sku-analytics.db`) — **read-only для агента, никаких записей.**
  `--mock` НЕ read-only: исторический `--mock` + `rewrite: true` удалил ~30 900 записей.
- Тесты — только `--db /tmp/test-<domain>.db`; проверка — `SELECT` или `check-db-freshness`
  (`mode=ro`). Прод-БД — только `SELECT`; `DROP` — только `wb_data_test`.
- Перед write подтвердить точный `db_path`/`pg_database` в конфиге утилиты.

## WB API: локальная спека — читать первой, не гуглить

- `docs/wb_api_swagger/` (13 YAML по доменам) — авторитетна и офлайн; портал за
  антиботом, зеркала дрейфуют. Любой вопрос — сначала
  `grep -n "supplier/orders" docs/wb_api_swagger/*.yaml`.
- Обновление: `bash download-api-specs.sh` (WB + Ozon через Edge/CDP); коммит вручную.
- Семантика `orders`/`sales` — `12-reports.yaml`; при сомнении читать `description:`
  эндпоинта/поля, а не Go-имена. Цитировать `file:line`.
- Лимиты, ретраи, ToolID, ключи — `dev_lessons.md` §1–2; конфиги выровнены на сваггер.
- Ozon: `docs/ozon_api_swagger/ozon_api.json` (456 путей); auth — `Client-Id` + `Api-Key`,
  все чтения POST + `last_item_id`; roadmap/gaps — `dev_manifest.md`.

## Данные PostgreSQL: три слоя

`API → downloaders (pkg/<domain>/) → RAW (public) → ANALYTICAL (analytical.) →
RECOMMENDATION (recommendation.) → tools (pkg/cardupdate, cmd/fix-utilities) → WB API`.

- RAW — как из API; существующие таблицы не мигрируем. ANALYTICAL — производные под
  бизнес-вопрос, имена `analytical.`. RECOMMENDATION — параметры действия, `status` +
  аудит, action-loop `pending → --dry-run → --stage → --apply → applied`.
- Таблица/view/matview, гибридная схема, конвенции — `dev_data_layers.md`
  (переопределяет `dev_v2_postgres.md` на вопросы слоёв).

## Компоненты вне пайплайна

- **`pkg/wbscraper` + `wb-scraper-collector`:** loopback 127.0.0.1:7780; запросы делает
  расширение, сервер WB API не зовёт; `POST /snapshot` — PG-only. Runbook: `inst.md`/`RUNBOOK.md`.
- **`extensions/poncho-wb-parser`:** MV3, TS+Vite; `npm run build|test|typecheck`; гэтчи
  (sourcemap:false, dedup-ключ, query_id remap) — `dev_lessons.md` §6.
- **`cmd/fix-utilities/`:** Smart Merge обязателен; `--stage/--dry-run/--apply`; `--apply`
  — только пользователь; `documents`/`kizMarked`/корзина — `dev_lessons.md` §4.

## Процесс реализации — субагенты (норма 09.12)

1. **Разведка** — `api-scout` (внешние API), `data-scout` (БД: схема, объёмы,
свежесть, качество), `web-scout` (веб: первоисточники, URL/дата/цитата); сам
координатор, если проб ≤3. 2. **План** — `EnterPlanMode`
+ «ок»; что меняем, что НЕ трогаем, альтернативы, риски, проверка. 3. **Код** —
`code-builder` (новые `pkg/<domain>/`, storage, CLI). 4. **Аудит кода** — `code-auditor`
(автор ≠ аудитор) + `downloader-audit`. 5. **Аудит прогона** — `run-auditor` (данные,
не код). 6. **Финал** — `repo-gardener`.

**Стартовая карточка обязательна:** репо/ветка, канон-файлы, задача/границы, команды
проверок, периметр/бюджет, абсолютные пути отчёта/журнала, project/topic kb, живые пробы.
Без карточки — отказ. Дисциплина координатора (досылки только ADDENDUM после отчёта) —
`~/.zcode/AGENTS.md` § «Субагенты».

**Исключения** (координатор сам): правка ≤1 файла, тесты, доки, README, shell-раннеры,
ops-скрипты, память/журнал. **Гейт:** первый `Write` в `pkg/<новый домен>/` — только через
`code-builder` или строкой в плане «почему делаю сам».

## Semantic Audit (норма 04.12)

Планы по бизнес-показателям (продажи, заказы, остатки, возвраты, деньги) — аудит до кода:
рабочая сессия пишет **только `kb_say`-заметки** в `poncho-ai/business-logic` (**`kb_ask`
не используется**); self-check `semantic-audit` (SA-1..SA-10); ревью — субагент-аналитик
(живые пересчёты, MCP `pg-readonly-test`/`pg-readonly`); итог — `kb_say`. Вопросы Go/TS —
роль `expert` (`impl-go`/`impl-ts`).

## Development Guides

Полная карта с приоритетами — `dev_manifest.md` → «Карта документов разработчика».
Ключевые: `ai_manifest.md` (дисциплина), `dev_manifest.md` (архитектура, immutable),
`dev_solid.md` (Go), `dev_best_practices.md` (куда класть код), `dev_lessons.md` (гэтчи),
`dev_v2_downloader.md` + `dev_v2_postgres.md` (загрузчики), `dev_data_layers.md` (слои),
`dev_swagger_reusable_packages.md` (write-утилиты), `dev_v3_scrub.md`, `dev_api_tools.md`,
`dev_money_reports.md`, `dev_pg_maintenance.md`, `dev_region_sales_replacement.md`,
`dev_wb_*.md`, `docs/mpstats_api/phase-registry.md`.

**Правило:** более специфичный документ побеждает более общий.

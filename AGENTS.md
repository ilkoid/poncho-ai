# AGENTS.md — poncho-ai (указатель на CrossMind)

**Долговременные правила, guardrails, операции и гэтчи проекта живут в CrossMind** (MCP `crossmind`, Skill `crossmind`; Project `ilkoid/poncho-ai`). Этот файл — короткий указатель, а не канон: его сжимают по объёму — знание переживает сжатие только в CM.

## Начало рабочей сессии

1. Загрузи Skill `crossmind` и выполни §2–3: `context_init` (harness, `external_session_id`, `working_directory`, `project.repo_full_name` = `ilkoid/poncho-ai`) → bootstrap `imperative`: `dev_manifest.md` (manifest) → `ai_manifest.md` → «poncho-ai — карта артефактов разработки (ссылки)».
2. Правила, решения, гэтчи ищи в CM: `knowledge_search` с `context` сессии (теги `golang`/`poncho-ai`/доменные), полный текст — `knowledge_get`.
3. Долговременное знание сохраняй в CM (`knowledge_create`/`knowledge_update`), а не в этот файл.

## Если в CM чего-то не хватает — ищи локально в Markdown-файлах (`~/dev/poncho-ai`)

- Ядро: `dev_manifest.md`, `ai_manifest.md`, `dev_solid.md`, `dev_best_practices.md`, `dev_lessons.md`.
- Доменные гайды (в CM не импортированы, только ссылки): `dev_v2_downloader.md`, `dev_v2_postgres.md`, `dev_v3_scrub.md`, `dev_swagger_reusable_packages.md`, `dev_data_layers.md`, `dev_api_tools.md`, `dev_money_reports.md`, `dev_pg_maintenance.md`, `dev_region_sales_replacement.md`, `dev_wb_promo_fixes.md`, `dev_wb_stocks_data_notes.md`, `dev_wb_chat_robot.md`, `dev_pdf.md`, `docs/mpstats_api/phase-registry.md`.
- Карта «документ → путь → когда открывать → приоритет»: CM-запись «poncho-ai — карта артефактов разработки (ссылки)» и таблица в `dev_manifest.md`.

## Канонический полный текст прежнего AGENTS.md — в CM

`knowledge_get` id `93da1b7a-9a3b-4ea6-a89f-386a42ced3c3` («poncho-ai — AGENTS.md: guardrails, операции, маршрут субагентов»): guardrails, `.env`/секреты, пайплайн, WB API safety, DB reality, локальная спека WB, слои PG, субагенты, Semantic Audit. При расхождении локального файла и CM верить CM.

## Минимум до/без CM

- Проверки: `go build ./...`, `go vet ./...`, `go test ./...`; линтер: `golangci-lint run --new ./...`.
- Секреты — только из `/Users/ilkoid/dev/poncho-ai/.env` или env; хардкод секретов запрещён.
- **MASS WRITES FORBIDDEN:** никаких bulk-write в WB/Ozon Content API — только staging / `--dry-run`; `--apply` запускает только пользователь.
- Прод-БД и `/var/db` — только `SELECT`; тесты — `--db /tmp/test-<domain>.db`.

⚠ Локальный `AGENTS.md` — указатель, не источник импорта в CM: не переимпортировать его как канон по `source_name`.

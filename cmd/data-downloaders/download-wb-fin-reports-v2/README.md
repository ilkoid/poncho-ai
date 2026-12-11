# download-wb-fin-reports-v2 — сырьё финансовых отчётов WB в PostgreSQL

PG-only загрузчик сырья для юнит-экономики: без витрины, себестоимости и
налога. Четыре части прогона:

| Часть | Ручки WB | Таблицы |
|---|---|---|
| `headers` | `POST /api/finance/v1/sales-reports/list` | `sales_report_headers` |
| `rows` | `POST /api/finance/v1/sales-reports/detailed` (rrdId-курсор) | `sales_report_rows` |
| `acquiring` | `POST /api/finance/v1/acquiring/list` + `/detailed` | `acquiring_report_headers`, `acquiring_report_rows` |
| `tariffs` | `GET /api/v1/tariffs/commission` (common-api) | `commission_tariffs` (снапшот на дату) |

**`--apply` отсутствует: домен только читает.** Загрузчик не вызывает ни одной
write-ручки WB API (WB API Safety / MASS WRITES FORBIDDEN). Пишет только в
PG-таблицы RAW-слоя (schema `public`).

## Быстрый старт

```bash
# из корня репо (там же .env)
set -a; source .env; set +a

# mock: MockSource + DiscardWriter, БД НЕ открывается вообще (ни API, ни PG)
go run ./cmd/data-downloaders/download-wb-fin-reports-v2 \
  --config cmd/data-downloaders/download-wb-fin-reports-v2/config.yaml --mock

# dry-run: реальные API, запись отключена, БД НЕ открывается, схема НЕ создаётся
go run ./cmd/data-downloaders/download-wb-fin-reports-v2 \
  --config cmd/data-downloaders/download-wb-fin-reports-v2/config.yaml --dry-run \
  --from 2026-12-01 --to 2026-12-01

# live-смоук в тестовую базу (запись только в wb_data_test)
go run ./cmd/data-downloaders/download-wb-fin-reports-v2 \
  --config cmd/data-downloaders/download-wb-fin-reports-v2/config.yaml \
  --pg-database wb_data_test --from 2026-12-01 --to 2026-12-01 --verbose

# прод-полный прогон (запускает владелец)
go run ./cmd/data-downloaders/download-wb-fin-reports-v2 \
  --config cmd/.configs/download-all/download-wb-fin-reports-v2-PG.yaml
```

Флаги: `--config`, `--pg-database`, `--mock`, `--dry-run`, `--only` (CSV;
пусто = все 4), `--days`, `--from`, `--to`, `--verbose`.

Период:
- `--from`/`--to` (вместе) — используются как есть (YYYY-MM-DD или RFC3339);
- иначе `--days` (флаг главнее `fin_reports.days`, дефолт 2) дней,
  **заканчиваясь вчера по МСК**: `days=1` — только вчера, `days=2` — вчера и
  позавчера. Сегодняшний daily-отчёт ещё не сформирован.

`--pg-database` перекрывает `storage.pg_database`; env `PGDATABASE` при
расхождении с целевой базой — фатальная ошибка (гард ambient PGDATABASE),
затем `VerifyDatabase` сверяет фактическую `current_database()`.

## Таблицы (schema `public`, RAW-слой)

```
sales_report_headers   (report_id BIGINT PK, seller_finance_name, date_from DATE,
                        date_to DATE, create_date DATE, currency, report_type SMALLINT,
                        13 *Sum DOUBLE PRECISION, payment_schedule, loaded_at)
sales_report_rows      (rrd_id BIGINT UNIQUE NOT NULL, realizationreport_id BIGINT,
                        все 76 полей wb.RealizationReportRow 1:1; даты TEXT,
                        суммы DOUBLE PRECISION, quantity/delivery_amount/return_amount INT,
                        is_cancel/is_legal_entity BOOLEAN, loaded_at)
                        + индексы (realizationreport_id), (sale_dt), (nm_id, sale_dt)
acquiring_report_headers (report_id BIGINT PK, seller_finance_name, date_from DATE,
                        date_to DATE, create_date DATE, currency,
                        acquiring_fee_sum, acquiring_fee_vat_sum, loaded_at)
acquiring_report_rows  (rrd_id BIGINT UNIQUE NOT NULL, report_id BIGINT, acq_date/sale_date
                        TEXT, doc_type_name, nm_id BIGINT, retail_amount/acquiring_fee/
                        acquiring_fee_vat DOUBLE PRECISION, acquiring_bank, tin, kpp,
                        invoice_number, invoice_date, shk_id BIGINT, srid, currency,
                        loaded_at) + индексы (report_id), (nm_id)
commission_tariffs     (snapshot_date DATE NOT NULL, subject_id BIGINT NOT NULL,
                        subject_name, parent_id BIGINT, parent_name, 12 kgvp* DOUBLE PRECISION,
                        loaded_at, PRIMARY KEY (snapshot_date, subject_id))
```

Типы: `BIGINT` для всех WB-ID (`nm_id`, `report_id`, `rrd_id`, `shk_id`,
`gi_id`, `subject_id`, `parent_id` — int4 не хватает), деньги —
`DOUBLE PRECISION`, булевы — нативный `BOOLEAN`, счётчики
(`quantity`/`delivery_amount`/`return_amount`) — `INTEGER`. `loaded_at`
заполняется DDL-дефолтом `now()` и в INSERT-префиксы не входит.

## Семантика записи

- **headers / rows / acquiring** — upsert по естественному ключу
  (`report_id` / `rrd_id`): ретро-изменения отчётов перезаписывают строку.
  Пустой ответ — валидный no-op (не ошибка, **ничего не затирает**: delete нет).
- **tariffs** — снапшот: `DELETE WHERE snapshot_date = $1` + `INSERT` в одной
  транзакции. Пустой ответ — **ошибка**, старый снапшот не трогается.
- Ошибка части копится в `Result.Errors`, остальные части выполняются;
  exit code 1 при `Errors > 0`.
- Все writers берут **один** `pg_advisory_xact_lock` первым statement'ом
  транзакции: ключ `0x5756423046494E52` («WVB0FINR», decimal
  6293290304401919570), не пересекается с contentdirs (`WVB0DIRS`) и
  contentdict (`WVB0CONT`). Чанк multi-row INSERT — 500 строк.

## `--mock` и `--dry-run`

- `--mock` — `MockSource` + `DiscardWriter`; детерминированный полный цикл
  (2 шапки/3 строки отчётов, 1 шапка/2 строки эквайринга, 2 тарифа). БД не
  открывается вообще, API не вызывается.
- `--dry-run` — реальные API-вызовы + `DiscardWriter`, запись отключена,
  схема не создаётся, БД не открывается вовсе.

## Лимиты

Finance-ручки — персональный лимит **1 req/min, burst 1**
(`docs/wb_api_swagger/13-finances.yaml`); `tariffs/commission` — 1 req/min,
burst 2 (`docs/wb_api_swagger/10-rates.yaml:70`). Клиент дополнительно держит
минимальный интервал между реальными запросами. `SetRateLimit` вызывается до
первого запроса для toolID `finance_sales_reports_list`, `finance_sales_report`
(detailed), `finance_acquiring_report`, `tariffs_commission`. Ретраи —
`wb.retry_attempts: 10`, `wb.retry_epsilon_ms: 110`.

## Конфиг

Смоук: `cmd/data-downloaders/download-wb-fin-reports-v2/config.yaml`
(`pg_database: wb_data_prod` — локальная база и есть тестовая среда; прод —
VPS2). Прод-конфиг:
`cmd/.configs/download-all/download-wb-fin-reports-v2-PG.yaml`.

Секретов в YAML нет: токен резолвится из env по имени
`fin_reports.api_key_env` (дефолт `WB_STAT`); finance-запросы дополнительно
получают ключ `WB_API_KEY` через `SetFinanceKey` (multi-scope, чтобы шлюз
`s2s-finance` не отверг statistics-scoped токен 401).

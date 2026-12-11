# download-wb-content-dirs-v2 — справочники значений WB Content API в PostgreSQL

PG-only загрузчик «второго эшелона» справочников карточек: допустимые значения
характеристик. Девять ручек категории «Контент»:

| Ручка | Что кладёт |
|---|---|
| `GET /content/v2/directory/colors` | `wb_content_dir_colors` |
| `GET /content/v2/directory/kinds` | `wb_content_dir_kinds` |
| `GET /content/v2/directory/countries` | `wb_content_dir_countries` |
| `GET /content/v2/directory/seasons` | `wb_content_dir_seasons` |
| `GET /content/v2/directory/vat` | `wb_content_dir_vat` |
| `GET /api/content/v2/directory/tnved/all` | `wb_content_dir_tnved` |
| `GET /api/content/v2/directory/okpd/all` | `wb_content_dir_okpd` |
| `GET /content/v2/directory/tnved?subjectID=` | `wb_content_dir_subject_tnved` (`isKiz`) |
| `GET /api/content/v2/directory/okpd?subjectId=` | `wb_content_dir_subject_okpd` |

Значения характеристик конкретных карточек **не качаются** — это словари
допустимых значений (`card_characteristics` — другой источник).

**`--apply` отсутствует: домен только читает.** Загрузчик не вызывает ни одной
write-ручки WB API (WB API Safety / MASS WRITES FORBIDDEN). Пишет только в
PG-таблицы `wb_content_dir_*`.

## Быстрый старт

```bash
# из корня репо (там же .env)
set -a; source .env; set +a

# mock: MockSource + DiscardWriter, БД НЕ открывается вообще (ни API, ни PG)
go run ./cmd/data-downloaders/download-wb-content-dirs-v2 \
  --config cmd/data-downloaders/download-wb-content-dirs-v2/config.yaml --mock

# dry-run: реальные API, запись отключена, схема НЕ создаётся;
# БД открывается только на чтение списка предметов
go run ./cmd/data-downloaders/download-wb-content-dirs-v2 \
  --config cmd/data-downloaders/download-wb-content-dirs-v2/config.yaml --dry-run

# только глобальные справочники (7 запросов, смоук в локальной wb_data_prod)
go run ./cmd/data-downloaders/download-wb-content-dirs-v2 \
  --config cmd/data-downloaders/download-wb-content-dirs-v2/config.yaml \
  --only colors,kinds,countries,seasons,vat,tnved_all,okpd_all

# subject-ручки по двум предметам (статический список — БД не нужна для чтения)
go run ./cmd/data-downloaders/download-wb-content-dirs-v2 \
  --config cmd/data-downloaders/download-wb-content-dirs-v2/config.yaml \
  --only tnved_subjects,okpd_subjects --subject-id 69 --subject-id 11

# прод-полный прогон (запускает владелец)
go run ./cmd/data-downloaders/download-wb-content-dirs-v2 \
  --config cmd/.configs/download-all/download-wb-content-dirs-v2-PG.yaml
```

Флаги: `--config`, `--pg-database`, `--mock`, `--dry-run`, `--only` (CSV;
пусто = все 9), `--subject-id` (repeatable), `--verbose`.

`--pg-database` перекрывает `storage.pg_database`; env `PGDATABASE` при
расхождении с целевой базой — фатальная ошибка (гард ambient PGDATABASE),
затем `VerifyDatabase` сверяет фактическую `current_database()`.

## Таблицы (schema `public`, RAW-слой)

```
wb_content_dir_colors          (name TEXT PK, parent_name TEXT, loaded_at)
wb_content_dir_kinds           (kind TEXT PK, loaded_at)
wb_content_dir_countries       (country_id BIGINT PK, name, full_name, loaded_at)
wb_content_dir_seasons         (season TEXT PK, loaded_at)
wb_content_dir_vat             (rate TEXT PK, loaded_at)
wb_content_dir_tnved           (tnved TEXT PK, description, loaded_at)
wb_content_dir_okpd            (okpd2 TEXT PK, description, loaded_at)
wb_content_dir_subject_tnved   (PK (subject_id, tnved), is_kiz BOOLEAN, loaded_at)
                               + индексы (subject_id), (tnved)
wb_content_dir_subject_okpd    (PK (subject_id, okpd2), loaded_at)
                               + индексы (subject_id), (okpd2)
```

**Коды — только `TEXT`, байт-в-байт, без нормализации:** ТН ВЭД — 10 цифр,
часть кодов с ведущим нулём (`0101210000`), часть без (`4015900000`); ОКПД2 —
8 или 12 символов с точками (`01.11.11`, `01.11.11.110`). Никакого trim,
дополнения нулями и валидации длины/формата нет. `country_id`/`subject_id` —
`BIGINT`, `is_kiz` — нативный `BOOLEAN`. `loaded_at` заполняется DDL-дефолтом
`now()` и в INSERT-префиксы не входит.

FK на `wb_content_subjects` **нет**: домены независимы, порядок загрузки не
должен ломать запись. Список предметов для subject-ручек читается из
`wb_content_subjects` (создаётся `download-wb-content-dict-v2`).

## Режимы и гейты

- **G1**: пустой ответ глобального справочника после 3 попыток — ошибка,
  ни один Writer-метод не вызывается (старые строки целы). Все глобальные
  справочники собираются ДО первой записи.
- **G2**: пустой subject-ответ (0 кодов) легитимен: предмет остаётся в scope,
  его старые строки удаляются (предмет существует, кодов нет).
- **G3**: все subject-ответы пусты при непустом списке — ошибка, замена этого
  справочника не выполняется. Ошибка отменяет запись только subject-таблицы:
  глобальные справочники к этому моменту уже записаны (они самодостаточны).
  Если часть предметов упала, а успешные ответы пусты, — fail-closed: таблица
  не трогается, устаревшие строки остаются (потеря данных хуже устаревания).
- **G4**: ошибки отдельных предметов после 3 попыток — успешные записываются,
  scope = только успешные (упавшие не затираются), наружу error/exit 1.
- **G5**: невалидное имя в `--only` — ошибка до API-вызовов и до открытия БД.
- **G6**: dedup first-wins; конфликт значения того же ключа — ошибка без записи.

Семантика записи:
- глобальные справочники — полная замена таблицы в одной транзакции
  (advisory-замок → DELETE → чанковые INSERT 500);
- subject-привязки — scoped replace в одной транзакции на пакет:
  `DELETE WHERE subject_id = ANY(scope)` + чанковые INSERT.

Все writers берут **один** `pg_advisory_xact_lock` первым statement'ом
транзакции: ключ `0x5756423044495253` («WVB0DIRS»), не пересекается с
contentdict (`0x57564230434F4E54` «WVB0CONT»).

## `--mock` и `--dry-run`

- `--mock` — `MockSource` + `DiscardWriter`; детерминированный полный цикл
  (7 глобальных справочников + 2 предмета). БД не открывается вообще, API не
  вызывается. `subject_ids` игнорируются с предупреждением.
- `--dry-run` — реальные API-вызовы + `DiscardWriter`, запись отключена, схема
  не создаётся. БД открывается **только на чтение** списка предметов, если
  `--subject-id` не задан; при статических ID БД не открывается вовсе.

## Скорость

Девять ручек делят одно ведро категории «Контент» (100 req/min, интервал
600 мс, всплеск 5 — `docs/wb_api_swagger/02-items.yaml`):
`SetRateLimit("get_wb_colors", ...)` + `ShareRateLimit` на восемь остальных
toolID → один лимитер на все девять ручек. Ретраи — `wb.retry_attempts: 10`,
`wb.retry_epsilon_ms: 110`. Полный прогон subject-ручек по 554 предметам ≈
1 108 запросов, ~12–18 минут. Встроен в конец ночного блока (Phase 6c на Mac,
6b на VPS2) — после `download-wb-content-dict-v2` и подальше от cards
(Phase 1), чтобы не делить с ними ведро «Контент». Ручной прогон днём — вне
окна промо-блока (на VPS2 10:00).

## Конфиг

Смоук: `cmd/data-downloaders/download-wb-content-dirs-v2/config.yaml`
(`pg_database: wb_data_prod` — локальная база и есть тестовая среда; прод —
VPS2). Прод-конфиг:
`cmd/.configs/download-all/download-wb-content-dirs-v2-PG.yaml`
(`wb_data_prod` на VPS2). Секретов в YAML нет: токен категории «Контент» — env
`WB_API_CONTENT_KEY` (`.env`), имя — `content_dirs.api_key_env`; резолв: env
по имени, иначе `wb.api_key`.

Встроен в ночные `download-all.sh` (Mac, Phase 6c) и `download-all-v2.sh`
(VPS2, Phase 6b) — строго после `download-wb-content-dict-v2`
(subject-ручки читают `wb_content_subjects`).

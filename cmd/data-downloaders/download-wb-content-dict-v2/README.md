# download-wb-content-dict-v2 — справочник WB Content API в PostgreSQL

PG-only загрузчик структуры каталога WB: родительские категории → предметы →
характеристики предметов. Три ручки категории «Контент»:

| Ручка | Что кладёт |
|---|---|
| `GET /content/v2/object/parent/all` | `wb_content_parent_categories` |
| `GET /content/v2/object/all` (offset/limit) | `wb_content_subjects` |
| `GET /content/v2/object/charcs/{subjectId}` | `wb_content_characteristics` |

Значения характеристик конкретных карточек **не качаются** — это словарь
структуры (`card_characteristics` — другой источник).

**`--apply` отсутствует: домен только читает.** Загрузчик не вызывает ни одной
write-ручки WB API (WB API Safety / MASS WRITES FORBIDDEN). Полный прогон
пишет только в PG-таблицы `wb_content_*`.

## Быстрый старт

```bash
set -a; source /Users/ilkoid/dev/poncho-ai/.env; set +a

# mock: MockSource + DiscardWriter, БД НЕ открывается вообще (ни API, ни PG)
go run ./cmd/data-downloaders/download-wb-content-dict-v2 \
  --config cmd/data-downloaders/download-wb-content-dict-v2/config.yaml --mock

# dry-run: реальные API, HWM читается из БД read-only, запись отключена,
# схема НЕ создаётся
go run ./cmd/data-downloaders/download-wb-content-dict-v2 \
  --config cmd/data-downloaders/download-wb-content-dict-v2/config.yaml --dry-run

# частичный прогон одной категории (смоук, wb_data_test из config.yaml)
go run ./cmd/data-downloaders/download-wb-content-dict-v2 \
  --config cmd/data-downloaders/download-wb-content-dict-v2/config.yaml --parent-id 479

# прод-полный прогон (parent_ids: [] в прод-конфиге; запускает владелец)
go run ./cmd/data-downloaders/download-wb-content-dict-v2 \
  --config cmd/.configs/download-all/download-wb-content-dict-v2-PG.yaml
```

`--pg-database` перекрывает `storage.pg_database`; env `PGDATABASE` при
расхождении с целевой базой — фатальная ошибка (гард ambient PGDATABASE),
затем `VerifyDatabase` сверяет фактическую `current_database()`.

## Таблицы (schema `public`, RAW-слой)

```
wb_content_parent_categories (parent_id PK, name, is_visible, updated_at)
wb_content_subjects          (subject_id PK, parent_id, subject_name,
                              parent_name, updated_at)
                              + индекс wb_content_subjects_parent_idx (parent_id)
wb_content_characteristics   (PK (subject_id, charc_id), name, required,
                              unit_name, max_count, popular, charc_type,
                              has_filter, is_variable, exist_named_field,
                              updated_at)
                              FK subject_id → wb_content_subjects ON DELETE CASCADE
wb_content_meta              (key PK, int_value, updated_at)
```

Все WB-ID — `BIGINT`, булевы — нативный `BOOLEAN`. `updated_at` заполняется
DDL-дефолтом `now()` и в INSERT-префиксы не входит.

`wb_content_meta` хранит три персистентных high-water mark последнего
**полного** прогона: `parent_categories_high_water`, `subjects_high_water`,
`characteristics_high_water`. Частичный прогон мету не читает и не пишет.

## Режимы

### Полный (оба effective-набора пусты)

1. `parent/all` → first-wins dedup; пусто → ошибка, записей нет.
2. Чтение HWM; родительский гейт **до** скачивания.
3. Скачиваются ВСЕ предметы и характеристики; пустой ответ ретраится (3
   попытки всего), затем `addErr` либо accepted allow-флагом.
4. Гейты subjects/charcs **после** скачивания.
5. `ReplaceAll` — одна транзакция: advisory-замок → повторная проверка трёх
   гейтов по свежим HWM → DELETE → чанковые INSERT (500) → upsert трёх HWM.
   Сбой/краш → rollback: старый словарь и HWM целы.

`--force-full` пропускает **только** HWM-гейты (ре-бейзлайн всех трёх
измерений); пустые/выборочные guards остаются. **Требует пустых
`parent_ids`/`subject_ids`, иначе ошибка на старте.**

### Частичный (непустой `parent_ids` или `subject_ids`)

- `parent_ids`: `UpsertParents` только выбранных категорий (без DELETE), затем
  `ReplaceSubjectScope` — **одна транзакция на весь выбранный scope**:
  shrink-гард до DELETE → DELETE subjects по parent_id (каскад) → upsert
  subjects → явный DELETE характеристик по новому составу → INSERT.
  Все скачивания завершаются до первой записи; ошибка скачивания → записей нет.
- `subject_ids`: `ReplaceCharacteristicsBySubject` — добор характеристик
  предмета, одна tx на предмет; несуществующий предмет → ошибка (EXISTS).

**`parent_ids` и `subject_ids` одновременно — запрещено** (ошибка на старте Run
до любых API-вызовов): scope мог бы удалить предмет, после чего EXISTS добора
упал бы уже после коммита scope. Категории и добор — два раздельных прогона.

**Приоритет флагов:** effective-наборы = `union(YAML content_dict.parent_ids,
все повторяемые --parent-id)` и `union(YAML content_dict.subject_ids, все
повторяемые --subject-id)`. Непустой любой
effective-набор → частичный прогон; оба пусты → полный.

### `--mock`

`--mock` **игнорирует `parent_ids`/`subject_ids` с предупреждением в лог** и
гоняет детерминированный полный mock-цикл (2 категории, 4 предмета, 2
характеристики на предмет). БД не открывается вообще — mock работает без
PG-настроек и без `PG_PASSWORD`.

### `--dry-run`

Реальные API-вызовы + `DiscardWriter`. БД открывается (`NewPool` +
`VerifyDatabase`), HWM читается read-only и сеется в писатель — гейты полного
прогона моделируются (`res.StoppedOnHighWater`). Схема не создаётся, запись
отключена.

## Allow-флаги и shrink-гард

**Правила `allow_empty_*` (полный прогон — per-dimension skip HWM-гейта):**

- `--allow-empty-subjects`: пустой список предметов категории не ошибка;
  `EmptySubjectsParents++`. **Снимает ОБА гейта — subjects И charcs**
  (характеристики пустых subjects не скачаны, иначе `N_charcs < H_charcs`
  остановил бы прогон). Понижение HWM этого измерения — осознанное, с warning.
- `--allow-empty-charcs`: пустой ответ характеристик предмета не ошибка;
  `EmptyCharcsSubjects++`; снимает **только** гейт charcs.
- Глобально 0 предметов/характеристик — ошибка **вне зависимости от allow**.
- Без реально сработавшего allow-флага (счётчик = 0) skip = false.

**Правила в частичном прогоне:**

- `--allow-empty-subjects`: категория исключается из scope
  `ReplaceSubjectScope` — её старые строки и характеристики остаются, warning с
  ID. `--allow-shrink` при этом НЕ нужен (пустой список предметов — не сжатие).
- `--allow-empty-charcs`: subjects непусты, charcs пусты (ветка
  `ReplaceSubjectScope`) — это сжатие набора характеристик, поэтому нужен
  **`--allow-shrink`**. В ветке `subject_ids`-добора пустой набор при
  существующем предмете → `0, nil` без shrink-гарда: `--allow-shrink` НЕ нужен.

**`--allow-shrink`** разрешает сжатие scope частичного прогона (новый набор
меньше текущего: короткая страница `GetAllSubjectsLazy`, легитимная чистка).
Без флага сжатие — отказ с ошибкой **до** любого DELETE:
- subjects-ветка: потерянные предметы по спискам, за вычетом переехавших в
  другую выбранную категорию (`lost \ moved` — переезд A→B не ложное сжатие);
- charcs-ветка: `curCount > len(new)` (stale-характеристики переехавшего
  предмета видны до DELETE).
Штатный `--allow-empty-charcs` без `--allow-shrink` в ветке категории даёт
отказ — это защита от молчаливой потери набора.

## HWM и его сброс

Понижение HWM ниже зафиксированного возможно только:
- `--force-full` — явный ре-бейзлайн всех трёх измерений;
- сработавший `--allow-empty-*` — понижение только своего измерения, с warning.

Запасной ручной сброс (операция администратора, только с доступом к БД):

```sql
DELETE FROM wb_content_meta
WHERE key IN ('parent_categories_high_water',
              'subjects_high_water',
              'characteristics_high_water');
```

После сброса первый полный прогон штатно ляжет в baseline (пустая meta → нули).

`HighWaterMarks` читается так: таблицы нет или она пуста → нули; в непустой
таблице присутствуют не все три ключа → **ошибка** (corrupt meta, а не
дозаполнение нулями), прогон без записей.

## Конкурентность

Все четыре писателя (`ReplaceAll`, `UpsertParents`, `ReplaceSubjectScope`,
`ReplaceCharacteristicsBySubject`) берут **один** `pg_advisory_xact_lock`
(константа `0x57564230434F4E54` «WBCONT») первым statement'ом транзакции.
Замок — **per-tx, не per-run**.

**Full и partial запускать строго ПОСЛЕДОВАТЕЛЬНО; одновременный запуск не
поддерживается.** Частичный прогон — последовательность транзакций
(`UpsertParents` → `ReplaceSubjectScope` → per-subject добор), между которыми
полный прогон может закоммититься; атомарность внутри категорийного scope
(переезд A→B) обеспечена одной tx, но разрыв между scope и добором остаётся.

## Скорость

Три ручки делят одно ведро категории «Контент» (100 req/min, интервал 600 мс,
всплеск 5 — `docs/wb_api_swagger/02-items.yaml`): `SetRateLimit` на
`get_wb_parent_categories` + `ShareRateLimit` на `get_wb_subjects` и
`get_wb_characteristics` → один лимитер на все три. Лимиты — `content_dict.
rate_limits` (4 ключа на ручку), ретраи — `wb.retry_attempts: 10`,
`wb.retry_epsilon_ms: 110`.

## Конфиг

Смоук: `cmd/data-downloaders/download-wb-content-dict-v2/config.yaml`
(`pg_database: wb_data_test`). Прод:
`cmd/.configs/download-all/download-wb-content-dict-v2-PG.yaml`
(`wb_data_prod`, `parent_ids: []`). Секретов в YAML нет: токен категории
«Контент» — env `WB_API_CONTENT_KEY` (`.env`), имя — `content_dict.api_key_env`;
резолв: env по имени, иначе `wb.api_key`.

Встроен в ночные `download-all.sh` (Mac, Phase 6c) и `download-all-v2.sh`
(VPS2, Phase 6b) — до `download-wb-content-dirs-v2` (тот читает
`wb_content_subjects`). Ручной прогон — `--parent-id` / `--subject-id`.

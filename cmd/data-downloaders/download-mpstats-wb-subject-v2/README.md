# download-mpstats-wb-subject-v2

Загрузчик рыночной аналитики MPStats по **WB**: предметы нашей вселенной
(матчинг `public.cards` ↔ справочник предметов MPStats) → дневные потоки,
товары, топ-200 продавцов, поисковые запросы → категорийный rollup
(справочник категорий, мост «предмет→категория», дневные тоталы и топ-200
продавцов категорий фокуса). Домен `pkg/mpstats/`, PostgreSQL-only.
`--mock` = DiscardWriter (ноль обращений к БД).

Ручки и квота: `docs/mpstats_api/README.md`, `rest-endpoints.md`.
Реестр фаз и наборы (в т.ч. перенос в ARM_AI): `docs/mpstats_api/phase-registry.md`.

## Фазы

- **A (всегда, ≈3 запроса)**: справочник предметов + матчинг карточек.
  Гейт свежести (TTL) — встроен.
- **B (4 фазы × 255 предметов)**: `subjects_by_date`, `items`, `sellers`,
  `keywords` → `mpstats_subject_daily/_items/_sellers/_keywords`.
- **C**: `categories_list` (C1, 1 запрос → `mpstats_categories`),
  `subject_categories` (C2, 255 → мост `mpstats_subject_categories`),
  `category_daily` + `category_sellers` (C3, 200+200 → топ-200 категорий
  фокуса по Σrevenue моста → `mpstats_category_daily/_sellers`).

Окно — 28 дней (d1=d2−27, d2=вчера). Идемпотентность: upsert по PK,
перепрогон самолечит дыры.

## Наборы `--phases` (квота: полный прогон ≈1500+ запросов из 30К/сутки)

```
--phases full         # все 8 фаз (дефолт; опечатка имени набора/фазы — fail-fast)
--phases catchup      # без B: догон C-блока (≈656)
--phases positions    # без B: снимок позиций/долей нашего продавца (состав = catchup)
--phases nofocus      # B + C1, без rollup (≈1023; мост C2 тоже скипнут — точный
                      #   эквивалент старого rollup=false: {skip: [category_daily, category_sellers]})
--phases nocategories # только B (≈1023)
```

Наборы и `phases.default` настраиваются в yaml (`mpstats.phases.sets.<имя>.skip`);
опечатка в имени набора или фазы — ошибка запуска ДО первого запроса.
Разлучить пару окна доли одним skip'ом нельзя: ровно одна из фаз
`category_daily`/`category_sellers` в skip-листе — ошибка запуска
«скипайте обе или ни одну» (F1, P4.2).
Приоритет: CLI `--phases` > `phases.default` > legacy-флаги (депрекированы,
только чтение старых конфигов; см. таблицу миграции в phase-registry.md).

## Allow-list фокуса C3 (P4.2)

Фокус C3 = топ `max_categories` по весу Σrevenue моста **∪ allow-list** —
фиксированные пути, которые надо качать даже вне топа:

```yaml
mpstats:
  category_allowlist:
    - "Аксессуары/Перчатки и варежки"
```

CLI: `--allow-category <path>` — повторяемый, значения ДОБАВЛЯЮТСЯ к yaml-набору.
Allow-пути вне топа добавляются в конец фокуса с Weight=0 и качаются обеими
ручками C3 в том же окне (+2 запроса/день на путь); путь, уже в топе, не
дублируется. Опечатка пути — не ошибка: 2 запроса + warn (витрины не
отбрасываем), прогон продолжается.

## Журнал прогонов `mpstats_runs`

Один прогон = одна строка: phase_set, окно d1/d2, статус
(`ok|errors|failed|interrupted`), счётчики строк по фазам, `phases_disabled`
(скип набором), `phases_ttl_skipped` (скип гейтами свежести) и
`phase_snapshots` JSONB (P4.2: фактический срез каждой фазы на момент записи,
`{фаза: 'YYYY-MM-DD'}`; NULL — строка до P4.2, срезы не собраны или таблицы
фаз пусты; MAX — верхняя граница свежести, не гарантия полноты окна —
детали в phase-registry.md §8). Пишется всегда, включая падения; ретенция
не ограничена (≈1 строка/день). Гранты read-only: `mcp_ro`, `arm_ai_ro`.

## Доля продавца (конвенция, доказано пробами 05.12)

```
доля = seller.revenue / Σ(mpstats_category_daily.revenue)  -- полная ниша, ТО ЖЕ окно BETWEEN d2-27 AND d2
```

Делить на сумму топ-200 (и на `summary` ручки — он ≡ топ-200 до рубля)
запрещено: покрытие топ-200 ≈72% выручки ниши. `position` = ранг в топ-200;
отсутствие строки продавца ≠ доля 0. Полные правила: phase-registry.md §5-6.

## Запуск

```
# раннер (VPS2/локально) — прокидывает флаги в утилиту:
bash run-mpstats-wb-subject-v2.sh                    # полный прогон (ночной крон VPS2)
bash run-mpstats-wb-subject-v2.sh --phases catchup   # догон C-блока

# напрямую:
go run ./cmd/data-downloaders/download-mpstats-wb-subject-v2 \
  --config cmd/.configs/download-all/download-mpstats-wb-subject-v2-PG.yaml \
  [--phases <имя>] [--allow-category <путь>]... [--mock] [--dry-run]
```

Флаги: `--config`, `--phases`, `--date` (дата снапшота d2, YYYY-MM-DD;
default вчера), `--limit-subjects N` (смоук), `--refresh-subjects`,
`--max-categories`, `--allow-category <path>` (повторяемый; доп. категория
фокуса C3 поверх топа, добавляется к yaml `category_allowlist`),
`--categories-ttl-days`, `--subject-categories-ttl-days`,
`--pg-database`, `--mock`, `--dry-run`. Секрет: `MPSTATS_TOKEN` из `.env`
(никогда не в argv). Пейсер 30 req/min, ретраи 429 по канону загрузчиков.

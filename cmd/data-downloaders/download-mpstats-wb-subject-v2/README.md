# download-mpstats-wb-subject-v2

Загрузчик рыночной аналитики MPStats по **WB**: предметы нашей вселенной
(матчинг `public.cards` ↔ справочник предметов MPStats) → дневные потоки,
товары, топ-200 продавцов, поисковые запросы → категорийный rollup
(справочник категорий, мост «предмет→категория», дневные тоталы и топ-200
продавцов категорий фокуса) → семантика поиска (частотность слов, запросы и
позиции наших топ-SKU, P5). Домен `pkg/mpstats/`, PostgreSQL-only.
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
- **D (P5, kb/54)**: `keyword_frequency` (D1, GET `/keywords/frequency` ≤600
  слов, TTL 7д) и `item_keywords` (D2, POST `/items/{nmId}/keywords` ≤2×200
  SKU, TTL 7д) → 4 таблицы ниже.

Окно — 28 дней (d1=d2−27, d2=вчера). Идемпотентность: upsert по PK,
перепрогон самолечит дыры.

## Фазы D: семантика поиска (P5)

Две фазы сырья для семантического ядра — частотность слов и запросы/позиции
наших SKU. Исполняются после C (только если прогон не упал квотой/сетью).

**D1 `keyword_frequency`** — годовой+ ряд частотности ПРОИЗВОЛЬНОГО слова
(полная история с 09.2022, ~217 точек, НЕДЕЛЬНЫЙ шаг, свежая точка = вчера;
проба 08.12 скорректировала разведку «52 недели»):

- seed = `keywords_watchlist` (yaml ∪ CLI `--allow-keyword`) ∪ топ-3 слов
  каждого предмета из свежайшего снапшота P3 (`mpstats_subject_keywords`);
- глобальный кап `keywords_max_words` (600): watchlist первыми, автотопы
  добираются round-robin по предметам — кап не выкидывает целые ниши;
- TTL per word (7д, по `MAX(fetched_at)` слова) — ДО запроса;
- таблица `mpstats_keyword_frequency` PK `(keyword, date)`, ряд слова
  переписывается целиком (канон истории провайдера).

**D2 `item_keywords`** — запросы и позиции КОНКРЕТНОГО SKU (окно 28д):

- фокус = топ `item_keywords_top_skus` (200) по Σ`for_pay` окна из
  **`public.operational_sales`** (единственное настоящее нетто: R*-возвраты
  отрицательные; `public.sales` отвергнут аудитом kb/54 N2 — там возвраты
  ПОЛОЖИТЕЛЬНЫЕ) ∪ `item_keywords_sku_allowlist` (yaml ∪ CLI `--allow-sku`);
- TTL per SKU (7д, по `MAX(snapshot_date)`): ответ несёт всё окно 28д по
  дням — недельный прогон сохраняет дневную гранулярность без 96% повторов;
- страницы по 500 (AG-Grid), ≤ `item_keywords_max_pages` (2) → скоуп
  «топ-1000 слов SKU по count» — документированная граница (прецедент P3);
  `words_total`/`pages_fetched` в строках фиксируют скоуп;
- 3 таблицы: `mpstats_item_keywords` (снапшот слов, PK nm_id+snapshot_date+
  query), `mpstats_item_keyword_positions` (sparse-позиции по датам, PK+date),
  `mpstats_item_visibility_daily` (ПОТОК дневной видимости SKU, PK nm_id+date,
  last-write-wins);
- **поле `auto` ПОЛИМОРФНО** (kb/54 N1): объект `{cpm, original_position,
  ad_type, ad_position}` = активная автокампания → `ad_*` заполнены; ЧИСЛО `0`
  (≈31% точек) = кампании нет → ВСЕ `ad_*` NULL. `avg_organic_position` /
  `organic_position` / `ad_original_position` бывают null → хранится NULL, не 0
  (R4). Обе формы + nullable покрыты золотой живой пробой
  `pkg/mpstats/testdata/itemkw-probe-golden.json`.

Квота: первый прогон D — полная выкачка (≤1000 запросов, ~35–40 МБ), далее
≈143 запроса/день в среднем (TTL 7д) из запаса 10К wb_external.

## Наборы `--phases` (квота: полный прогон ≈1500+D запросов из 30К/сутки)

```
--phases full         # все 10 фаз (дефолт; опечатка имени набора/фазы — fail-fast)
--phases catchup      # без B и D: догон C-блока (≈656)
--phases positions    # без B, D ЖИВУТ: снимок позиций/долей 799 + позиций слов наших SKU
--phases nofocus      # B + C1, без rollup и D (≈1023; мост C2 тоже скипнут — точный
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
(`ok|errors|failed|interrupted`), счётчики строк по фазам (B/C + 6 колонок D:
`keyword_words`, `keyword_freq_rows`, `item_skus`, `item_keyword_rows`,
`item_keyword_pos_rows`, `item_visibility_rows` — P5, идемпотентный ALTER,
NULL у строк до P5), `phases_disabled` (скип набором), `phases_ttl_skipped`
(скип гейтами свежести) и `phase_snapshots` JSONB (P4.2: фактический срез
каждой фазы на момент записи, `{фаза: 'YYYY-MM-DD'}`, с P5 — до 13 ключей;
NULL — строка до P4.2, срезы не собраны или таблицы фаз пусты; MAX — верхняя
граница свежести, не гарантия полноты окна — детали в phase-registry.md §8).
Пишется всегда, включая падения; ретенция не ограничена (≈1 строка/день).
Гранты read-only: `mcp_ro`, `arm_ai_ro`.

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
`--allow-keyword <слово>` (повторяемый, P5: целевое слово D1 поверх seed'а,
добавляется к yaml `keywords_watchlist`; при скипнутой D1 — warn),
`--allow-sku <nm_id>` (повторяемый, P5: доп. SKU фокуса D2, добавляется к
yaml `item_keywords_sku_allowlist`; при скипнутой D2 — warn),
`--categories-ttl-days`, `--subject-categories-ttl-days`,
`--pg-database`, `--mock`, `--dry-run`. Секрет: `MPSTATS_TOKEN` из `.env`
(никогда не в argv). Пейсер 30 req/min, ретраи 429 по канону загрузчиков.

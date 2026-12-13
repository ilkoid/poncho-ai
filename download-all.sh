#!/bin/bash
# WB Full Data Refresh — simple dual-backend (PostgreSQL + SQLite)
#
# Usage: bash download-all.sh [days]
#
# Как пользоваться:
#   1. Закомментируй строку с утилитой → она пропускается
#   2. Раскомментируй → снова работает
#   3.days — опционально, передаётся только в утилиты с --days
#
# Два прогона: сначала PostgreSQL, потом SQLite.
# Чтобы запустить только один бэкенд — закомментируй весь блок Pass 1 или Pass 2.
#
# В конце печатается Summary: список упавших утилит (⚠️ FAIL помечается сразу).
# Код выхода скрипта = 1, если хоть одна утилита упала.
#
# Перед каждой утилитой — целевая оптимизация её таблиц в PG (maint <group>):
# VACUUM (ANALYZE) для upsert-churn таблиц, ANALYZE для снапшот-гигантов.
# Группы и тиры — в cmd/.configs/download-all/pg-maintenance-PG.yaml.
# Фаза 7 — лёгкий ANALYZE всех таблиц (свежие статистики для дневных отчётов).
# По субботам — Фаза 8: REINDEX CONCURRENTLY тяжёлых таблиц (без локов).
#
# Прогон вручную на Mac: запускай под caffeinate, чтобы сон Mac не рвал длинные
# фазы (прогон ~50 мин): caffeinate -is bash download-all.sh

export PGHOST="${PGHOST:-localhost}"
export PGPORT="${PGPORT:-5432}"
export PGUSER="${PGUSER:-postgres}"

PONCHO="$(cd "$(dirname "$0")" && pwd)"
C="$PONCHO/cmd/.configs/download-all"
DAYS="${1:-}"

# go run <пакет> требует cwd внутри модуля — скрипт может вызываться не из
# чекаута (cron, абсолютный путь); иначе все шаги падают «go.mod not found»
cd "$PONCHO" || { echo "FAIL: не могу зайти в $PONCHO" >&2; exit 1; }

# ── Load .env if present (local-run support; harmless on VPS where env is exported) ──
if [ -f "$PONCHO/.env" ]; then
  set -a
  . "$PONCHO/.env"
  set +a
fi

# ── Single-instance lock (portable: mkdir is atomic on macOS & Linux; flock is macOS-absent) ──
LOCKDIR="$PONCHO/.download-all.lock"
if ! mkdir "$LOCKDIR" 2>/dev/null; then
  echo "SKIP: другой прогон уже идёт (lock: $LOCKDIR)" >&2
  exit 0
fi
trap 'rmdir "$LOCKDIR" 2>/dev/null' EXIT INT TERM

# ── Fail fast if PG is unreachable (default localhost:5432 unless overridden via .env).
#    Проверяем pg_isready (протокол PG), не nc -z: ночью 05-06.09.2026 nc «подключался»
#    к спящему хосту (SYN-прокси?), а утилиты падали с no route to host. ──
PG_HOST="${PGHOST}"; PG_PORT="${PGPORT}"
PG_ISREADY="$(command -v pg_isready || echo /opt/homebrew/opt/libpq/bin/pg_isready)"
if [ -x "$PG_ISREADY" ]; then
  "$PG_ISREADY" -h "$PG_HOST" -p "$PG_PORT" -t 5 >/dev/null 2>&1 || PG_DOWN=1
else
  nc -z -w 5 "$PG_HOST" "$PG_PORT" 2>/dev/null || PG_DOWN=1
fi
if [ "${PG_DOWN:-0}" = "1" ]; then
  echo "FAIL: PostgreSQL $PG_HOST:$PG_PORT не отвечает. Проверь PGHOST/PGPORT/PG_PWD в $PONCHO/.env" >&2
  exit 1
fi

# ── Failure tracking: Summary в конце перечисляет упавшие утилиты ──
FAILED=()
RUN_COUNT=0

# run — обёртка над "go run <pkg> …". Имя утилиты = basename каталога из $3.
run() {
  local name; name="$(basename "$3")"
  RUN_COUNT=$((RUN_COUNT + 1))
  "$@"
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    FAILED+=("$name (exit $rc)")
    echo "⚠️  FAIL: $name (exit $rc)" >&2
  fi
  return "$rc"
}

# maint <group> — целевая оптимизация таблиц утилиты ДО её запуска:
# VACUUM (ANALYZE) для upsert-churn таблиц, ANALYZE для снапшот-гигантов
# (группы и тиры — в pg-maintenance-PG.yaml). Падение НЕ блокирует загрузку —
# в Summary попадает как pg-maintenance[<group>].
maint() {
  RUN_COUNT=$((RUN_COUNT + 1))
  go run "$PONCHO/cmd/data-maintenance/pg-maintenance" --config "$C/pg-maintenance-PG.yaml" --group "$1"
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    FAILED+=("pg-maintenance[$1] (exit $rc)")
    echo "⚠️  FAIL: pg-maintenance[$1] (exit $rc)" >&2
  fi
  return "$rc"
}

START=$SECONDS

###############################################################################
#  PASS 1: PostgreSQL
###############################################################################

PG_START=$SECONDS
echo ""
echo "═══════  Pass 1: PostgreSQL  ═══════"

# ── Phase 0: Funnel CSV — первым в очереди на дневную квоту СОЗДАНИЯ отчётов
#    (20/сутки на ключ, 11-analytics.yaml:163; внешние сервисы с нашим ключом
#    съедают её до утра: 30–31.10 исчерпана уже к 07:25 → обе машины падали).
#    03:00 = до дренажа. Промо-фаза днём заберёт этот же отчёт через resume
#    (resume: true в конфиге, периоды совпадают день-в-день при days: 30) —
#    второй create не нужен. Без --days: период всегда от конфига ──
echo "── Phase 0: Funnel CSV ──"
run go run "$PONCHO/cmd/data-downloaders/download-wb-funnel-csv-v2" --config "$C/download-wb-funnel-csv-v2-PG.yaml" --backend postgres

# ── Phase 1: Catalog ──
echo "── Phase 1: Catalog ──"

maint cards
run go run "$PONCHO/cmd/data-downloaders/download-wb-cards-v2" --config "$C/download-wb-cards-v2-PG.yaml" --backend postgres
maint prices
run go run "$PONCHO/cmd/data-downloaders/download-wb-prices-v2" --config "$C/download-wb-prices-PG.yaml" --backend postgres
maint onec-data
maint onec-prices
run go run "$PONCHO/cmd/data-downloaders/download-1c-data-v2" --config "$C/download-1c-data-v2-PG.yaml" --backend postgres
maint onec-rests
run go run "$PONCHO/cmd/data-downloaders/download-1c-rests-v2" --config "$C/download-1c-rests-PG.yaml" --backend postgres

# ── Phase 2: Feedbacks ──
echo "── Phase 2: Feedbacks ──"

maint feedbacks
run go run "$PONCHO/cmd/data-downloaders/download-wb-feedbacks-v2" --config "$C/download-wb-feedbacks-PG.yaml" --backend postgres ${DAYS:+--days=$DAYS}

# ── Phase 3: Sales & Revenue ──
echo "── Phase 3: Sales & Revenue ──"

maint orders
run go run "$PONCHO/cmd/data-downloaders/download-wb-orders-v2" --config "$C/download-wb-orders-PG.yaml" --backend postgres
maint opsales
run go run "$PONCHO/cmd/data-downloaders/download-wb-opsales-v2" --config "$C/download-wb-opsales-PG.yaml" --backend postgres
maint sales
run go run "$PONCHO/cmd/data-downloaders/download-wb-sales-v2" --config "$C/download-wb-sales-PG.yaml" --backend postgres ${DAYS:+--days=$DAYS}

# ── Phase 3b: Fin reports (unit economics) ──
# PG-only, без --backend; строго после sales: общий лимит detailed 1 req/min,
# параллельный запуск даст 429. Горизонт — неделя (решение владельца 12.12).
run go run "$PONCHO/cmd/data-downloaders/download-wb-fin-reports-v2" --config "$C/download-wb-fin-reports-v2-PG.yaml" --days 7
# Регион-продажи (API) сняты 10.11.2026: ручка /api/v1/analytics/region-sale
# отключена WB окончательно — 404 «This method is deprecated» каждую ночь
# с 07.11 (release-notes id=590); из спеки 08.11 путь удалён. Данные даёт
# агрегат region-sales-agg в Phase 4 (region_sales_daily, живёт с 03.11).

# ── Phase 4: Stock & Logistics ──
echo "── Phase 4: Stock & Logistics ──"

maint stocks
run go run "$PONCHO/cmd/data-downloaders/download-wb-stocks-v2" --config "$C/download-wb-stocks-v2-PG.yaml" --backend postgres --date $(date +%Y-%m-%d)
maint stock-products
run go run "$PONCHO/cmd/data-downloaders/download-wb-stock-products-v2" --config "$C/download-wb-stock-products-PG.yaml" --backend postgres --date $(date +%Y-%m-%d)
maint stock-history
run go run "$PONCHO/cmd/data-downloaders/download-wb-stock-history-v2" --config "$C/download-wb-stock-history-PG.yaml" --backend postgres ${DAYS:+--days=$DAYS}
maint stock-history-metrics
run go run "$PONCHO/cmd/data-downloaders/download-wb-stock-history-v2" --config "$C/download-wb-stock-history-metrics-PG.yaml" --backend postgres ${DAYS:+--days=$DAYS}
maint supplies
run go run "$PONCHO/cmd/data-downloaders/download-wb-supplies-v2" --config "$C/download-wb-supplies-PG.yaml" --backend postgres ${DAYS:+--days=$DAYS}
maint fbs-orders
run go run "$PONCHO/cmd/data-downloaders/download-wb-fbs-orders-v2" --config "$C/download-wb-fbs-orders-PG.yaml" --backend postgres ${DAYS:+--days=$DAYS}
# Агрегат «продажи по регионам» (ANALYTICAL) из уже скачанного: order_feed ⋈
# orders ⋈ operational_sales по srid. Замена отчёта region-sale — WB отключает
# метод 3.11.2026 (release-notes id=590); фаза region-sales снята 10.11.2026.
maint region-sales-agg
run go run "$PONCHO/cmd/data-analyzers/build-region-sales-daily" --config "$C/region-sales-daily-PG.yaml"

# ── Phase 5: Advertising → ПЕРЕНЕСЕНО в download-all-promo.sh (крон 05:30) 17.10:
#    campaigns, promotion, funnel-agg, funnel-csv, search-vis — штормовые ручки
#    аг-рекламы/аг-аналитики вынесены в утренний прогон после волн финиширования
#    авто-кампаний (массовый флип 02:30–02:45, вторая волна ~05:15) — тощая
#    вселенная пар + спокойное окно ведер до старта внешних сервисов (~08:00). ──

# ── Phase 6: Catalog analytics — не штормовые методы (их per-method ведра
#    внешними сервисами не дренятся) ──
echo "── Phase 6: Catalog analytics ──"
maint penalties
run go run "$PONCHO/cmd/data-downloaders/download-wb-penalties-v2" --config "$C/download-wb-penalties-v2-PG.yaml" --backend postgres
maint item-rating
run go run "$PONCHO/cmd/data-downloaders/download-wb-item-rating-v2" --config "$C/download-wb-item-rating-v2-PG.yaml" --backend postgres
maint whremains
run go run "$PONCHO/cmd/data-downloaders/download-wb-whremains-v2" --config "$C/download-wb-whremains-v2-PG.yaml" --backend postgres --date $(date +%Y-%m-%d)

# ── Phase 6b: Size availability — аналитический снапшот «недоступно на WB,
#    но лежит на 1С»: analytical.size_availability_daily(+_sizes_daily) +
#    reports/size-availability-<дата>.html. Сырьё готово (стоки — Phase 4,
#    остатки 1С — Phase 1). ──
echo "── Phase 6b: Size availability (analytical) ──"
run go run "$PONCHO/cmd/data-analyzers/size-availability-report" --config "$C/size-availability-PG.yaml"

# ── Phase 6c: Catalog directories — справочники WB Content API (PG-only):
#    wb-content-dict (категории/предметы/характеристики) → wb-content-dirs
#    (9 справочников значений). Строго после dict: subject-ручки dirs читают
#    список предметов из wb_content_subjects. Только по субботам (issue #6):
#    справочники меняются редко, а их полный обход — самый долгий код ночи
#    (13.12: 6ч11м, 7554×429) и главный источник 429 в общем ведре «Контент»
#    100 req/min (origin ag-content, жжёт не только наш конвейер). Ежедневным
#    данным свежесть справочников к утру не нужна. Обе утилиты
#    не принимают --backend: PG-only. ──
if [ "$(date +%u)" = "6" ]; then
  echo "── Phase 6c: Catalog directories ──"
  run go run "$PONCHO/cmd/data-downloaders/download-wb-content-dict-v2" --config "$C/download-wb-content-dict-v2-PG.yaml"
  run go run "$PONCHO/cmd/data-downloaders/download-wb-content-dirs-v2" --config "$C/download-wb-content-dirs-v2-PG.yaml"
else
  echo "── Phase 6c: skipped (справочники только по субботам; сегодня $(date +%A)) ──"
fi

# ── Phase 7: PG Maintenance — финальный лёгкий проход (ANALYZE всех таблиц,
#    чтобы дневные отчёты/анализаторы работали по свежим статистикам) ──
echo "── Phase 7: PG Maintenance (ANALYZE all) ──"

run go run "$PONCHO/cmd/data-maintenance/pg-maintenance" --config "$C/pg-maintenance-PG.yaml" --analyze-only

# ── Phase 8: Weekly deep pass — REINDEX CONCURRENTLY тяжёлых таблиц (без локов,
#    ~10-20 мин). Только по субботам; прерванная суббота догонится через неделю. ──
if [ "$(date +%u)" = "6" ]; then
  echo "── Phase 8: Weekly REINDEX CONCURRENTLY ──"
  run go run "$PONCHO/cmd/data-maintenance/pg-maintenance" --config "$C/pg-maintenance-PG.yaml" --reindex-concurrently
else
  echo "── Phase 8: skipped (REINDEX только по субботам; сегодня $(date +%A)) ──"
fi

PG_ELAPSED=$(( SECONDS - PG_START ))

###############################################################################
#  Summary
###############################################################################

TOTAL=$(( SECONDS - START ))
echo ""
echo "═══════  Summary  ═══════"
if [ "${#FAILED[@]}" -eq 0 ]; then
  echo "✔ Все утилиты завершились успешно ($RUN_COUNT/$RUN_COUNT)"
else
  echo "✗ Не выполнились (${#FAILED[@]} из $RUN_COUNT):"
  printf '  ✗ %s\n' "${FAILED[@]}"
fi
echo "PG:     $((PG_ELAPSED / 60))m $((PG_ELAPSED % 60))s"
#echo "Total:  $((TOTAL / 60))m $((TOTAL % 60))s"

[ "${#FAILED[@]}" -eq 0 ] || exit 1

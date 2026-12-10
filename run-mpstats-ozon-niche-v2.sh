#!/bin/bash
# run-mpstats-ozon-niche-v2.sh — ежедневный рыночный бенчмарк ниш Ozon из
# MPStats на VPS2 (этапы O1–O3): download-mpstats-ozon-niche-v2 → RAW-таблицы
# raw.ozon_mpstats_* в ОТДЕЛЬНОЙ Ozon-БД (ozon_data_prod).
#
# Креды разделены (решение 09.12):
#   - MPSTATS_TOKEN — из poncho-ai/.env;
#   - PG_* (хост/порт/юзер/пароль) — из poncho-oz/.env (Ozon-БД, креды рядом
#     с проектом по Ozon; на VPS2 это корпбаза 10.120.24.155, локально на Mac —
#     127.0.0.1).
# Ozon-ветка жжёт отдельный пул ozon_external (10 000/день), с WB-прогоном
# (07:35) за квоту не конкурирует.
#
# Слот: 11:00 — после WB download-all-v2 (00:05), MPStats WB (07:35) и
# промо (10:00-…); утилита лёгкая (2 ниши ≈ 12 запросов: 8 O1 + 2 продавцов
# + 2 keywords), пересечение с промо
# некритично. Upsert идемпотентен — ручной перезапуск безопасен.
#
# Usage: bash run-mpstats-ozon-niche-v2.sh [EXTRA-флаги утилиты]
#        bash run-mpstats-ozon-niche-v2.sh --limit-niches 1   # смоук
#        bash run-mpstats-ozon-niche-v2.sh --mock             # без API/БД
# Образец crontab-строки:
#   0 11 * * *  /bin/bash /home/ilkoid/go-workspace/src/poncho-ai/run-mpstats-ozon-niche-v2.sh >> /home/ilkoid/go-workspace/src/poncho-ai/logs/mpstats-ozon-niche-cron.log 2>&1

export PATH="$PATH:/usr/local/go/bin:${HOME}/go/bin"

PONCHO="$(cd "$(dirname "$0")" && pwd)"
UTIL="$PONCHO/cmd/data-downloaders/download-mpstats-ozon-niche-v2"
CFG="$PONCHO/cmd/.configs/download-all/download-mpstats-ozon-niche-v2-PG.yaml"
OZ_ENV="${OZ_ENV:-$PONCHO/../poncho-oz/.env}"

mkdir -p "$PONCHO/logs"
LOGFILE="$PONCHO/logs/mpstats-ozon-niche-v2-$(date +%F).log"
exec > >(tee -a "$LOGFILE") 2>&1
log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"; }
find "$PONCHO/logs" -name 'mpstats-ozon-niche-v2-*.log' -mtime +30 -delete 2>/dev/null || true

# ── .env: токен из poncho-ai, креды Ozon-БД — из poncho-oz ──
if [ ! -f "$PONCHO/.env" ]; then
    echo "FAIL: нет $PONCHO/.env (MPSTATS_TOKEN)" >&2
    exit 1
fi
if [ ! -f "$OZ_ENV" ]; then
    echo "FAIL: нет $OZ_ENV (PG_* для Ozon-БД)" >&2
    exit 1
fi
set -a
# shellcheck disable=SC1091 # путь динамический; секреты в lint не тащим
. "$PONCHO/.env"
# shellcheck disable=SC1091
. "$OZ_ENV"
set +a

# Ozon-ветка: целевая база задаётся ТОЛЬКО конфигом (ozon_data_prod). На VPS2
# в poncho-ai/.env лежит PGDATABASE=wb_data_prod (для WB-контура): она бы
# перекрыла pg_database через GetDefaults, поэтому снимаем её здесь. Гард в CLI
# всё равно упадёт, если PGDATABASE останется заданной.
unset PGDATABASE

MISSING=()
[ -z "${MPSTATS_TOKEN:-}" ] && MISSING+=("MPSTATS_TOKEN")
[ -z "${PG_PWD:-}" ] && MISSING+=("PG_PWD")
[ -z "${PGHOST:-}" ] && MISSING+=("PGHOST")
[ -z "${PGUSER:-}" ] && MISSING+=("PGUSER")
if [ "${#MISSING[@]}" -gt 0 ]; then
    echo "FAIL: нет переменных: ${MISSING[*]}" >&2
    exit 1
fi

# ── git pull (non-fatal): свежий код в момент старта. go run собирает рабочее
#    дерево при каждом запуске, а единственный автоматический pull в чекауте —
#    ночной 00:05 (download-all-v2.sh): правки, запушенные днём, иначе ждут
#    сутки. --ff-only: прод-чекаут не должен наживать merge-коммиты; при
#    дивергенции/сети — WARNING и прогон на старом коде (данные важнее кода). ──
log "--- git pull ---"
if git -C "$PONCHO" pull --ff-only 2>&1; then
    log "git pull OK"
else
    log "WARNING: git pull failed, continuing with existing code"
fi

if ! command -v go >/dev/null 2>&1; then
    echo "FAIL: go не найден в PATH" >&2
    exit 1
fi
if ! pg_isready -h "$PGHOST" -p "${PGPORT:-5432}" -q; then
    echo "FAIL: PostgreSQL $PGHOST:${PGPORT:-5432} недоступен" >&2
    exit 1
fi

LOCK="$PONCHO/.mpstats-ozon-niche.lock"
if [ -e "$LOCK" ] && [ -z "$(find "$LOCK" -mmin -120 2>/dev/null)" ]; then
    log "WARN: протухший lock (>2ч) удаляю и продолжаю"
    rm -rf "$LOCK"
fi
if ! mkdir "$LOCK" 2>/dev/null; then
    log "SKIP: другой run-mpstats-ozon-niche-v2 уже идёт (lock: $LOCK)"
    exit 0
fi
trap 'rm -rf "$LOCK"' EXIT

log "START mpstats ozon-niche (Ozon-БД $PGHOST, db=ozon_data_prod)"
cd "$PONCHO" || { echo "FAIL: не могу зайти в $PONCHO" >&2; exit 1; }
go run "$UTIL" --config "$CFG" "$@"
RC=$?
log "DONE rc=$RC (лог: $LOGFILE)"
exit $RC

#!/bin/bash
# run-mpstats-wb-subject-v2.sh — ежедневный рыночный срез предметов WB из
# MPStats на VPS2 (крон 07:35): download-mpstats-wb-subject-v2 → RAW-таблицы
# public.mpstats_* в прод-БД (хост/пользователь из .env, как у card-diagnostics).
#
# Почему на VPS2 (решение 04.12): один токен MPStats на оба канала и общая
# дневная квота 30к (wb_external 10к) — прогон держим на ОДНОЙ машине, чтобы
# не жечь лимиты дублями; Mac-смоук 04.12 закрыл приёмку, прод-прогон живёт тут.
#
# Слот 07:35: после ночного download-all-v2 (00:05, ~50 мин — cards для
# матчинга свежие), за час до card-diagnostics 08:30; MPStats — внешний
# сервис, с WB-штормами не пересекается. Прогон ~253 предмета ≈ 530 запросов
# ≈ 18-20 мин (темп 30/мин). Upsert идемпотентен — ручной перезапуск безопасен;
# квота-исчерпание → честный exit 1 (Retry-After > 30 мин).
#
# Usage: bash run-mpstats-wb-subject-v2.sh [EXTRA-флаги утилиты]
#        bash run-mpstats-wb-subject-v2.sh --limit-subjects 3   # смоук
#        bash run-mpstats-wb-subject-v2.sh --mock               # без API/БД
# Образец crontab-строки:
#   35 7 * * *  /bin/bash /home/ilkoid/go-workspace/src/poncho-ai/run-mpstats-wb-subject-v2.sh >> /home/ilkoid/go-workspace/src/poncho-ai/logs/mpstats-wb-subject-cron.log 2>&1

# ── Окружение: cron видит урезанный PATH — дополним типовыми локациями go ──
export PATH="$PATH:/usr/local/go/bin:${HOME}/go/bin"

PONCHO="$(cd "$(dirname "$0")" && pwd)"
UTIL="$PONCHO/cmd/data-downloaders/download-mpstats-wb-subject-v2"
CFG="$PONCHO/cmd/.configs/download-all/download-mpstats-wb-subject-v2-PG.yaml"

# ── Лог: всё (stdout+stderr) дублируется в файл ──
mkdir -p "$PONCHO/logs"
LOGFILE="$PONCHO/logs/mpstats-wb-subject-v2-$(date +%F).log"
exec > >(tee -a "$LOGFILE") 2>&1
log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"; }
find "$PONCHO/logs" -name 'mpstats-wb-subject-v2-*.log' -mtime +30 -delete 2>/dev/null || true

# ── .env — канонический источник секретов (MPSTATS_TOKEN + PG_*) ──
if [ ! -f "$PONCHO/.env" ]; then
    echo "FAIL: нет $PONCHO/.env (MPSTATS_TOKEN/PG_PWD)" >&2
    exit 1
fi
set -a
# shellcheck disable=SC1091 # путь динамический; секреты в lint не тащим
. "$PONCHO/.env"
set +a

# ── Fail fast: обязательные переменные, go, PG ──
MISSING=()
[ -z "${MPSTATS_TOKEN:-}" ] && MISSING+=("MPSTATS_TOKEN")
[ -z "${PG_PWD:-}" ] && MISSING+=("PG_PWD")
[ -z "${PGHOST:-}" ] && MISSING+=("PGHOST")
[ -z "${PGUSER:-}" ] && MISSING+=("PGUSER")
if [ "${#MISSING[@]}" -gt 0 ]; then
    echo "FAIL: в .env нет: ${MISSING[*]}" >&2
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
    echo "FAIL: go не найден в PATH (cron? добавь локацию go в PATH внутри скрипта)" >&2
    exit 1
fi
if ! pg_isready -h "$PGHOST" -p "${PGPORT:-5432}" -q; then
    echo "FAIL: PostgreSQL $PGHOST:${PGPORT:-5432} недоступен (PGHOST/PGPORT/сеть?)" >&2
    exit 1
fi

# ── Lock: от наложения ручного и крон-прогона; протухший >2ч удаляем сами
#    (прогон ~20 мин; lock-ФАЙЛ от убитого прогона чистим как файл и как каталог) ──
LOCK="$PONCHO/.mpstats-wb-subject.lock"
if [ -e "$LOCK" ] && [ -z "$(find "$LOCK" -mmin -120 2>/dev/null)" ]; then
    log "WARN: протухший lock (>2ч) удаляю и продолжаю"
    rm -rf "$LOCK"
fi
if ! mkdir "$LOCK" 2>/dev/null; then
    log "SKIP: другой run-mpstats-wb-subject-v2 уже идёт (lock: $LOCK)"
    exit 0
fi
trap 'rm -rf "$LOCK"' EXIT

# ── Прогон: прод-конфиг (wb_data_prod на PGHOST из .env); утилита сама
#    даёт честный exit 1 при ошибках предметов / исчерпании квоты MPStats ──
log "START mpstats wb-subject (vps2, прод-БД $PGHOST)"
cd "$PONCHO" || { echo "FAIL: не могу зайти в $PONCHO" >&2; exit 1; }
go run "$UTIL" --config "$CFG" "$@"
RC=$?
log "DONE rc=$RC (лог: $LOGFILE)"
exit $RC

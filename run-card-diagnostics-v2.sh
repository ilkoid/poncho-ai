#!/bin/bash
# run-card-diagnostics-v2.sh — ежедневный срез card-early-diagnostics на VPS2 (крон 08:30).
#
# Пишет analytical.card_health_daily в прод-БД (хост/пользователь из .env:
# 10.120.24.155/wb_data_prod, arm_ai_admin — владелец БД) и рендерит HTML-дашборд
# в reports/ (xlsx отменён 30.11: артефакт конвейера — дашборд). Почту НЕ шлёт:
# дайджест и рассылку делает агентская среда ARM_AI — читает таблицу своим
# доступом (arm_ai_ro) и/или прикладывает готовый HTML; ручная отправка — флаг
# --mail утилиты (секция email в config.yaml, relay 10.120.11.31 из корпсети).
#
# Гард свежести встроен в утилиту (loadCoverage в query.go): пустые stocks/
# product_prices/card_sizes/supply_goods роняют прогон ДО пустого среза —
# ночной конвейер не доехал, утром это видно в логе, а не в вырожденном срезе.
#
# Usage: bash run-card-diagnostics-v2.sh
# Образец crontab-строки (утро: после ночного 00:05, до промо 10:00):
#   30 8 * * *  /bin/bash /home/ilkoid/go-workspace/src/poncho-ai/run-card-diagnostics-v2.sh >> /home/ilkoid/go-workspace/src/poncho-ai/logs/card-diagnostics-cron.log 2>&1

# ── Окружение: cron видит урезанный PATH — дополним типовыми локациями go ──
export PATH="$PATH:/usr/local/go/bin:${HOME}/go/bin"

PONCHO="$(cd "$(dirname "$0")" && pwd)"
UTIL="$PONCHO/cmd/data-analyzers/card-early-diagnostics"
DASH="$PONCHO/cmd/data-analyzers/card-health-dashboard"
HTML="$PONCHO/reports/card-health-$(date +%F).html"

# ── Лог: всё (stdout+stderr) дублируется в файл ──
mkdir -p "$PONCHO/logs" "$PONCHO/reports"
LOGFILE="$PONCHO/logs/card-diagnostics-v2-$(date +%F).log"
exec > >(tee -a "$LOGFILE") 2>&1
log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"; }
find "$PONCHO/logs" -name 'card-diagnostics-v2-*.log' -mtime +30 -delete 2>/dev/null || true

# ── .env — канонический источник секретов (PGHOST/PGUSER/PG_PWD на прод-БД) ──
if [ ! -f "$PONCHO/.env" ]; then
  echo "FAIL: нет $PONCHO/.env (PGHOST/PGUSER/PG_PWD)" >&2
  exit 1
fi
set -a
# shellcheck disable=SC1091 # путь динамический; секреты в lint не тащим
. "$PONCHO/.env"
set +a

# ── Fail fast: обязательные переменные, go, PG ──
MISSING=()
[ -z "${PG_PWD:-}" ] && MISSING+=("PG_PWD")
[ -z "${PGHOST:-}" ] && MISSING+=("PGHOST")
[ -z "${PGUSER:-}" ] && MISSING+=("PGUSER")
if [ "${#MISSING[@]}" -gt 0 ]; then
  echo "FAIL: в .env нет: ${MISSING[*]}" >&2
  exit 1
fi
if ! command -v go >/dev/null 2>&1; then
  echo "FAIL: go не найден в PATH (cron? добавь локацию go в PATH внутри скрипта)" >&2
  exit 1
fi
if ! pg_isready -h "$PGHOST" -p "${PGPORT:-5432}" -q; then
  echo "FAIL: PostgreSQL $PGHOST:${PGPORT:-5432} недоступен (PGHOST/PGPORT/сеть?)" >&2
  exit 1
fi

# ── Lock: не пересекаться с ночным download-all (свежесть источников среза);
#     свой lock — от ручного и крон-прогона друг поверх друга ──
if [ -d "$PONCHO/.download-all.lock" ]; then
  log "SKIP: идёт .download-all.lock — ночной конвейер ещё пишется, срез снимет завтрашний крон"
  exit 0
fi
LOCKDIR="$PONCHO/.card-diagnostics-v2.lock"
if ! mkdir "$LOCKDIR" 2>/dev/null; then
  log "SKIP: другой run-card-diagnostics-v2 уже идёт (lock: $LOCKDIR)"
  exit 0
fi
trap 'rmdir "$LOCKDIR" 2>/dev/null' EXIT INT TERM

cd "$PONCHO" || exit 1 # go run требует корня модуля

# ── Срез: популяция slow_start (пилот ОЭК, семаудит kb/24); режим дня
#     DELETE+INSERT по (snapshot_date, nm_id) — идемпотентен, перезапуск безопасен.
#     xlsx не делаем (30.11): артефакт конвейера — HTML-дашборд ниже ──
log "═══════ Срез card_health_daily (slow_start) ═══════"
go run "$UTIL" \
  --config "$UTIL/config.yaml" \
  --db wb_data_prod \
  --signals slow_start \
  --xlsx -
rc=$?
if [ "$rc" -ne 0 ]; then
  log "FAIL: срез не собран (exit $rc)" >&2
  exit 1
fi

# ── HTML-дашборд по свежему срезу (--db обязателен: дефолт конфига — тест-БД;
#     --config — пороги подсветки, из корня репо конфиг не виден) ──
log "═══════ HTML-дашборд → $HTML ═══════"
go run "$DASH" --config "$DASH/config.yaml" --db wb_data_prod --html "$HTML"
rc=$?
if [ "$rc" -ne 0 ] || [ ! -s "$HTML" ]; then
  log "FAIL: дашборд не собран (exit $rc, html: ${HTML:-нет})" >&2
  exit 1
fi
log "Готово: срез в analytical.card_health_daily + дашборд $HTML; рассылка — за плагином ARM_AI"

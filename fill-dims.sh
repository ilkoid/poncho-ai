#!/usr/bin/env bash
# fill-dims.sh — заполнение НУЛЕВЫХ габаритов WB из 1С: карточки → 1С → stage → diff → apply.
#
# Порядок (по требованию): сначала свежие карточки WB (documents/kizMarked для
# round-trip — максимально близко к моменту записи), затем свежие замеры 1С,
# затем staging/diff и реальный apply. Остатки (stocks) не качаем — конфиг
# с in_stock: false; если смените на true — верните фазу stocks из prepare-fix-dims.sh.
#
# Охват: артикулы 2025-2026 (config-years-25-26.yaml), только карточки с L=W=H=0.
# Предохранители: гард свежести кеша 24ч (apply откажет по протухшему кешу),
# only_new, стоп на первой ошибке валидации WB, лок от параллельных прогонов.
# Повторный запуск идемпотентен.
#
# Usage:  bash fill-dims.sh [конфиг]     (default: config-years-25-26.yaml)
#         bash fill-dims.sh --test-notify (проверить доставку в Telegram)
# Cron:   30 2 * * * bash /Users/ilkoid/dev/poncho-ai/fill-dims.sh >> /Users/ilkoid/dev/poncho-ai/logs/cron-fill-dims.log 2>&1
# Уведомления: Telegram на OK и FAILED (TG_BOT_TOKEN/TG_CHAT_ID в .env; TG_PROXY опционален).

set -euo pipefail

REPO="$(cd "$(dirname "$0")" && pwd)"
FIX="$REPO/cmd/fix-utilities/fix-card-dimensions-v1.5"
CFG="$FIX/${1:-config-years-25-26.yaml}"
DB="$HOME/dev/fix-dims.db"
STATUS="$REPO/logs/fill-dims-last-run.txt"
LOGFILE="$REPO/logs/cron-fill-dims.log"   # крон пишет сюда stdout/err (хвост для FAILED-уведомления)
STAGING_SUMMARY=""                        # сводка статусов staging для OK-уведомления (фаза 6)
TG_TAG=""                                 # тег машины в Telegram (задаётся после source .env)

# cron PATH минимален (/usr/bin:/bin) — добавляем homebrew (go), как в run-download-all-daily.sh
export PATH="/opt/homebrew/bin:$PATH"

# ── Telegram-уведомления (креды TG_BOT_TOKEN/TG_CHAT_ID в .env; TG_PROXY опционален). ──
#    Идиома соседей (download-all-v2.sh:51, run-nightly-download.sh:90): 0 = доставлено,
#    1 = нет (прогон не роняет). Токен передаётся curl через --config - (stdin), не в argv.
tg_send() {
    local text="$1" resp proxy_args=()
    if [ -z "${TG_BOT_TOKEN:-}" ] || [ -z "${TG_CHAT_ID:-}" ]; then
        echo "$(date '+%F %T') WARNING: TG_BOT_TOKEN/TG_CHAT_ID не заданы в ${REPO}/.env — уведомление пропущено" >&2
        return 1
    fi
    if [ -n "${TG_PROXY:-}" ]; then
        proxy_args=(--proxy "${TG_PROXY}")
    fi
    resp=$(printf 'url = "https://api.telegram.org/bot%s/sendMessage"\n' "$TG_BOT_TOKEN" \
        | curl -s --connect-timeout 10 --max-time 30 --config - ${proxy_args[@]+"${proxy_args[@]}"} \
            --data-urlencode "chat_id=${TG_CHAT_ID}" \
            --data-urlencode "text=${text}")
    if printf '%s' "$resp" | grep -q '"ok"[[:space:]]*:[[:space:]]*true'; then
        return 0
    fi
    echo "$(date '+%F %T') WARNING: Telegram отклонил отправку: ${resp:0:300}" >&2
    return 1
}

# --test-notify: проверить доставку в Telegram (без лока и без прогона фаз).
if [[ "${1:-}" == "--test-notify" ]]; then
    set -a; source "$REPO/.env"; set +a
    TG_TAG="${TG_TAG:-[Mac $(hostname -s 2>/dev/null || hostname)] fill-dims}"
    if tg_send "✅ ${TG_TAG}: тест Telegram OK ($(date '+%Y-%m-%d %H:%M:%S'), host $(hostname))"; then
        echo "OK: сообщение доставлено в Telegram"
        exit 0
    fi
    echo "FAIL: сообщение не доставлено (подробности выше)" >&2
    exit 1
fi

# Лок: не пускать второй прогон, пока живёт первый
LOCK="$REPO/.fill-dims.lock"
if ! mkdir "$LOCK" 2>/dev/null; then
    echo "$(date '+%F %T') ERROR: уже запущено (лок $LOCK). Если прошлый прогон точно завершён: rmdir $LOCK" >&2
    exit 1
fi

# Статус последнего прогона: OK/FAILED + время (ночными провалами можно поймать одним взглядом)
finish() {
    local rc=$? ts
    ts="$(date '+%F %T')"
    rmdir "$LOCK" 2>/dev/null || true
    if [[ $rc -eq 0 ]]; then
        echo "$ts OK" > "$STATUS"
        tg_send "✅ ${TG_TAG:-fill-dims} fill-dims: OK, ${ts}, host $(hostname)${STAGING_SUMMARY:+ · ${STAGING_SUMMARY}}" || true
    else
        echo "$ts FAILED rc=$rc" >> "$STATUS"
        local tail_log text
        tail_log="$(tail -25 "$LOGFILE" 2>/dev/null || true)"
        text="⛔ ${TG_TAG:-fill-dims} fill-dims: упал rc=${rc}, ${ts}, host $(hostname), лог: ${LOGFILE}

Хвост лога:
${tail_log}"
        text=${text:0:3500}
        tg_send "$text" || true
    fi
}
trap finish EXIT

set -a; source "$REPO/.env"; set +a
TG_TAG="${TG_TAG:-[Mac $(hostname -s 2>/dev/null || hostname)] fill-dims}"
if [[ -z "${WB_API_ANALYTICS_AND_PROMO_KEY:-}" && -z "${WB_API_KEY:-}" ]]; then
    echo "$(date '+%F %T') ERROR: в .env нет WB_API_ANALYTICS_AND_PROMO_KEY / WB_API_KEY" >&2
    exit 1
fi
for var in WB_API_CONTENT_KEY ONEC_API_URL ONEC_PIM_URL; do
    if [[ -z "${!var:-}" ]]; then
        echo "$(date '+%F %T') ERROR: в .env нет $var" >&2
        exit 1
    fi
done

# Пре-флайт доступности WB (гатч 12.10: VPN резал все *.wildberries.ru таймаутами).
# 000 = хост недоступен → fail fast с внятной причиной, без ночного цикла ретраев.
WB_CODE="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' https://content-api.wildberries.ru || true)"
if [[ "$WB_CODE" == "000" ]]; then
    echo "$(date '+%F %T') ERROR: content-api.wildberries.ru недоступен (http 000, таймаут) — проверить VPN/сеть" >&2
    exit 1
fi

cd "$REPO"
echo "=== $(date '+%F %T') fill-dims: конфиг $(basename "$CFG"), кеш $DB ==="

# 1. Свежие карточки WB (~7 мин, только чтение API)
echo "=== $(date '+%F %T') фаза 1: карточки WB ==="
go run "$REPO/cmd/data-downloaders/download-wb-cards-v2" \
    --config "$REPO/cmd/data-downloaders/download-wb-cards-v2/config-fixdims.yaml" \
    --backend sqlite --db "$DB"

# 2. Свежие данные 1С (товары + замеры, ~20 сек)
echo "=== $(date '+%F %T') фаза 2: 1С ==="
go run "$REPO/cmd/data-downloaders/download-1c-data-v2" \
    --config "$REPO/cmd/data-downloaders/download-1c-data-v2/config-fixdims.yaml" \
    --backend sqlite --db "$DB"

# 2.5. Корзина WB: полный список выгруженных карточек → cards_trash (чтение,
# ~60 страниц ≈ 1 мин). Корзинные недоступны для cards/update (400 «in the
# basket», инцидент 21–22.11) — stage пометит их skipped_basket, apply не
# увидит. Фаза не фатальна: при ошибке stage пойдёт по вчерашней таблице.
echo "=== $(date '+%F %T') фаза 2.5: корзина WB (trash-sync) ==="
go run "$FIX" --sync-trash --config "$CFG" \
    || echo "⚠️  sync-trash упал (код $?) — stage пойдёт по вчерашней cards_trash" >&2

# 3-4. Staging + diff (локально)
echo "=== $(date '+%F %T') stage ==="
go run "$FIX" --stage --config "$CFG"
echo "=== $(date '+%F %T') diff ==="
go run "$FIX" --diff --config "$CFG"

# 5. APPLY — реальная запись в WB (стоп при первой ошибке валидации)
echo "=== $(date '+%F %T') apply (запись в WB) ==="
go run "$FIX" --apply --config "$CFG"

# 6. Итог
echo "=== $(date '+%F %T') статусы staging ==="
if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "$DB" "SELECT status, COUNT(*) FROM fix_card_dimensions_staging GROUP BY status;"
    STAGING_SUMMARY="$(sqlite3 "$DB" "SELECT status || ' ' || COUNT(*) FROM fix_card_dimensions_staging GROUP BY status;" | paste -sd ',' -)"
fi
echo "=== $(date '+%F %T') fill-dims: готово ==="

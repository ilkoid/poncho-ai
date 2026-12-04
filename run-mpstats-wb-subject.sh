#!/usr/bin/env bash
# run-mpstats-wb-subject.sh — РУЧНОЙ прогон рыночного бенчмарка предмета WB
# из MPStats (download-mpstats-wb-subject-v2), запись в wb_data_prod.
#
# Крон НЕ установлен (пилот P1): прогон запускается пользователем вручную.
# Крон-слот — после недели зелёных прогонов (решение вне этой задачи).
#
# Прогон: ~256 предметов × 2 ручки + справочник (TTL 7д) ≈ 530 запросов
# из квоты 10 000 wb_external; темп 30/мин ≈ 18 мин. Upsert идемпотентен —
# повторный запуск безопасен.
#
# Запуск:  bash run-mpstats-wb-subject.sh                    — прод-прогон (wb_data_prod)
#          bash run-mpstats-wb-subject.sh --limit-subjects 3 — смоук на 3 предметах
#          EXTRA-флаги утилиты проходят напролёт ("$@").
set -euo pipefail

REPO="$(cd "$(dirname "$0")" && pwd)"
export PATH="/opt/homebrew/bin:$PATH"
set -a; source "$REPO/.env"; set +a

LOG="$REPO/logs/mpstats-wb-subject-$(date '+%Y-%m-%d-%H%M%S').log"
mkdir -p "$REPO/logs"

echo "=== MPStats рыночный бенчмарк предмета WB (запись в wb_data_prod) | лог: $LOG ==="
go run "$REPO/cmd/data-downloaders/download-mpstats-wb-subject-v2" \
    --config "$REPO/cmd/.configs/download-all/download-mpstats-wb-subject-v2-PG.yaml" \
    "$@" 2>&1 | tee "$LOG"

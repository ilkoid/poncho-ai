package mpstatsozon

import (
	"errors"

	"github.com/ilkoid/poncho-ai/pkg/mpstats"
)

// ErrQuotaExhausted — реэкспорт из mpstats: Ozon-ветка сидит на том же
// клиенте и той же семантике (429 с Retry-After порядка часов → exit 1).
var ErrQuotaExhausted = mpstats.ErrQuotaExhausted

// isQuotaExhausted сообщает, исчерпана ли дневная квота (для честного exit 1).
func isQuotaExhausted(err error) bool { return errors.Is(err, mpstats.ErrQuotaExhausted) }

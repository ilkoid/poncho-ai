package mpstatsozon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ============================================================================
// O5 (семантика поиска Ozon): обе ручки — GET через существующий sinpleGet.
// fbs не передаётся (норма Ozon). Новых toolID/лимитеров нет: клиент один,
// темп — rate_limit_per_min, ретраи — retry_attempts/ε, квота фатальна.
// ============================================================================

// KeywordFrequency возвращает всю историю слова плоским массивом
// (GET /keywords/frequency, O5/D1). Ручка без d1/d2 и без пагинации; порядок
// ответа — desc (новейшая точка первой), но это не контракт спеки. Пустое
// слово — ошибка до HTTP. Ответ не массив (null) — контрактный дрейф; пустой
// массив — валидное «нет данных» (nil, без ошибки). Дату каждой точки
// проверяем здесь: пустой/неразобранный ключ PK молча пропал бы на записи.
func (s *RESTSource) KeywordFrequency(ctx context.Context, keyword string) ([]KeywordFrequencyRow, error) {
	keyword = normalizeKeyword(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("keywords/frequency: пустой keyword")
	}
	q := url.Values{"keyword": {keyword}}
	var wire *[]json.RawMessage
	if err := s.sinpleGet(ctx, "/keywords/frequency", q, &wire); err != nil {
		return nil, fmt.Errorf("keywords/frequency %q: %w", keyword, err)
	}
	// Указатель различает [] (пустая история — валидна) и null/отсутствие
	// (контрактный дрейф: ручка всегда отдаёт массив).
	if wire == nil {
		return nil, fmt.Errorf("keywords/frequency %q: ответ не массив — контракт ручки изменился", keyword)
	}
	out := make([]KeywordFrequencyRow, 0, len(*wire))
	for _, raw := range *wire {
		var row KeywordFrequencyRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("keywords/frequency %q: decode row: %w", keyword, err)
		}
		if _, err := time.Parse("2006-01-02", row.Date); err != nil {
			return nil, fmt.Errorf("keywords/frequency %q: дата %q не разобрана (YYYY-MM-DD): %w",
				keyword, row.Date, err)
		}
		row.Keyword = keyword
		out = append(out, row)
	}
	return out, nil
}

// ItemKeywords возвращает ВСЕ слова SKU за [d1,d2] одним вызовом
// (GET /items/{id}/keywords, O5/D2). Пагинации у ручки нет (проба: 330 строк
// одним ответом). d1/d2 обязательны: дефолтное окно ручки — 30/31 день и не
// совпадает с окном конвейера (28), поэтому пустые/неразобранные даты — ошибка
// до HTTP. nmID <= 0 — ошибка. Ответ не массив (null) — контрактный дрейф.
// Source НЕ фильтрует строки (пустые query и дубли считает Downloader,
// репозиторий — второй рубеж): каждой строке заполняются NMID, SnapshotDate=d2,
// WindowD1=d1, WindowD2=d2. Длину positions Source не проверяет — это делает
// Downloader (нужен счётчик ошибок прогона).
func (s *RESTSource) ItemKeywords(ctx context.Context, nmID int64, d1, d2 string) ([]ItemKeywordRow, error) {
	if nmID <= 0 {
		return nil, fmt.Errorf("items/keywords: некорректный id=%d", nmID)
	}
	if strings.TrimSpace(d1) == "" || strings.TrimSpace(d2) == "" {
		return nil, fmt.Errorf("items/keywords %d: d1/d2 обязательны (дефолтное окно ручки не совпадает с окном конвейера)", nmID)
	}
	if _, err := time.Parse("2006-01-02", d1); err != nil {
		return nil, fmt.Errorf("items/keywords %d: d1 %q не разобран (YYYY-MM-DD): %w", nmID, d1, err)
	}
	if _, err := time.Parse("2006-01-02", d2); err != nil {
		return nil, fmt.Errorf("items/keywords %d: d2 %q не разобран (YYYY-MM-DD): %w", nmID, d2, err)
	}

	q := url.Values{
		"d1": {d1},
		"d2": {d2},
	}
	var wire *[]json.RawMessage
	path := "/items/" + strconv.FormatInt(nmID, 10) + "/keywords"
	if err := s.sinpleGet(ctx, path, q, &wire); err != nil {
		return nil, fmt.Errorf("items/%d/keywords: %w", nmID, err)
	}
	if wire == nil {
		return nil, fmt.Errorf("items/%d/keywords: ответ не массив — контракт ручки изменился", nmID)
	}
	out := make([]ItemKeywordRow, 0, len(*wire))
	for _, raw := range *wire {
		var row ItemKeywordRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("items/%d/keywords: decode row: %w", nmID, err)
		}
		row.NMID = nmID
		row.SnapshotDate = d2
		row.WindowD1, row.WindowD2 = d1, d2
		out = append(out, row)
	}
	return out, nil
}

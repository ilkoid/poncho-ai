package mpstatsozon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/ilkoid/poncho-ai/pkg/mpstats"
)

// RESTSource — Source поверх mpstats.Client (общий клиент WB-пакета:
// параметризован BaseURL, ретраи/pacing/ErrQuotaExhausted — те же).
//
// Конвенции (спека analytics-oz.yaml + пробы 09.12):
//   - простые параметры (path, d1, d2, groupBy, date) — в query;
//   - AG-Grid-обвязка (startRow/endRow/sortModel) — в JSON-body POST;
//   - fbs НЕ передаётся (решение владельца: на Ozon FBO-данные настоящие);
//   - «сегодня» в d1/d2 не передаём — даты готовит Downloader (d2=вчера).
type RESTSource struct {
	client *mpstats.Client
}

// NewRESTSource создаёт источник поверх готового клиента MPStats.
func NewRESTSource(c *mpstats.Client) *RESTSource { return &RESTSource{client: c} }

// gridBody — AG-Grid-обвязка для списковых ручек.
type gridBody struct {
	StartRow  int         `json:"startRow"`
	EndRow    int         `json:"endRow"`
	SortModel []sortModel `json:"sortModel,omitempty"`
}

type sortModel struct {
	ColID string `json:"colId"`
	Sort  string `json:"sort"`
}

// ListNichesPage выкачивает страницу справочника ниш на дату snapshotDate.
// Ответ — обложка AG-Grid {startRow, endRow, total, data}.
func (s *RESTSource) ListNichesPage(ctx context.Context, snapshotDate string, startRow, endRow int) (NichePage, error) {
	q := url.Values{}
	if snapshotDate != "" {
		q.Set("date", snapshotDate)
	}
	q.Set("type", "json")
	var env struct {
		StartRow int               `json:"startRow"`
		EndRow   int               `json:"endRow"`
		Total    int               `json:"total"`
		Data     []json.RawMessage `json:"data"`
	}
	if err := s.sinplePost(ctx, "/niche/list", q, gridBody{StartRow: startRow, EndRow: endRow}, &env); err != nil {
		return NichePage{}, fmt.Errorf("niche/list: %w", err)
	}
	rows := make([]NicheRow, 0, len(env.Data))
	for _, raw := range env.Data {
		var row NicheRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return NichePage{}, fmt.Errorf("niche/list: decode row: %w", err)
		}
		row.Raw = raw
		rows = append(rows, row)
	}
	return NichePage{Rows: rows, Total: env.Total}, nil
}

// NicheInfo возвращает карточку ниши с мостом к WB-предметам.
func (s *RESTSource) NicheInfo(ctx context.Context, nicheID int64) (NicheInfo, error) {
	var info NicheInfo
	path := "/niche/" + strconv.FormatInt(nicheID, 10)
	if err := s.sinpleGet(ctx, path, url.Values{}, &info); err != nil {
		return NicheInfo{}, fmt.Errorf("niche/%d: %w", nicheID, err)
	}
	return info, nil
}

// NicheByDate возвращает агрегаты ниши за [d1, d2] с гранулярностью groupBy
// (day|week|month; пусто → week). Ответ — плоский массив (без AG-Grid-обёртки).
func (s *RESTSource) NicheByDate(ctx context.Context, nicheID int64, d1, d2, groupBy string) ([]NicheDailyRow, error) {
	if groupBy == "" {
		groupBy = "week"
	}
	q := url.Values{
		"path":    {strconv.FormatInt(nicheID, 10)},
		"groupBy": {groupBy},
		"d1":      {d1},
		"d2":      {d2},
	}
	var wire []json.RawMessage
	if err := s.sinplePost(ctx, "/niche/by_date", q, json.RawMessage(`{}`), &wire); err != nil {
		return nil, fmt.Errorf("niche/by_date %d: %w", nicheID, err)
	}
	out := make([]NicheDailyRow, 0, len(wire))
	for _, raw := range wire {
		var w nicheDailyWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, fmt.Errorf("niche/by_date %d: decode row: %w", nicheID, err)
		}
		row := NicheDailyRow{
			NicheID:          nicheID,
			PeriodDate:       w.Period,
			Balance:          w.Balance,
			BalancePrice:     w.BalancePrice,
			AvgPrice:         w.AvgPrice,
			Items:            w.Items,
			ItemsWithSells:   w.ItemsWithSells,
			Brands:           w.Brands,
			BrandsWithSells:  w.BrandsWithSells,
			Sellers:          w.Sellers,
			SellersWithSells: w.SellersWithSells,
			Sales:            w.Sales,
			SalesEstimated:   w.SalesEstimated,
			Revenue:          w.Revenue,
			RevenueEstimated: w.RevenueEstimated,
			Comments:         w.Comments,
			Rating:           w.Rating,
			AvgSalePrice:     w.AvgSalePrice,
			Raw:              raw,
		}
		out = append(out, row)
	}
	return out, nil
}

// NicheItems выкачивает одну страницу топ-товаров ниши (sortModel revenue desc).
func (s *RESTSource) NicheItems(ctx context.Context, nicheID int64, d1, d2 string, startRow, endRow int) (NicheItemPage, error) {
	q := url.Values{
		"path": {strconv.FormatInt(nicheID, 10)},
		"d1":   {d1},
		"d2":   {d2},
	}
	var env struct {
		StartRow int               `json:"startRow"`
		EndRow   int               `json:"endRow"`
		Total    int               `json:"total"`
		Data     []json.RawMessage `json:"data"`
	}
	body := gridBody{
		StartRow:  startRow,
		EndRow:    endRow,
		SortModel: []sortModel{{ColID: "revenue", Sort: "desc"}},
	}
	if err := s.sinplePost(ctx, "/niche/items", q, body, &env); err != nil {
		return NicheItemPage{}, fmt.Errorf("niche/items %d: %w", nicheID, err)
	}
	rows := make([]NicheItemRow, 0, len(env.Data))
	for _, raw := range env.Data {
		var row NicheItemRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return NicheItemPage{}, fmt.Errorf("niche/items %d: decode row: %w", nicheID, err)
		}
		row.Raw = raw
		if row.NicheID == 0 {
			row.NicheID = nicheID
		}
		rows = append(rows, row)
	}
	return NicheItemPage{Rows: rows, Total: env.Total}, nil
}

// sinplePost — POST с телом любого типа через клиент MPStats.
func (s *RESTSource) sinplePost(ctx context.Context, path string, q url.Values, body any, out any) error {
	return s.client.PostJSON(ctx, path, q, body, out)
}

// sinpleGet — GET через клиент MPStats.
func (s *RESTSource) sinpleGet(ctx context.Context, path string, q url.Values, out any) error {
	return s.client.GetJSON(ctx, path, q, out)
}

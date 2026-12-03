// Package wb: v3 adverts-метод (advertIds-режим) + маппер v3 → AdvertDetail.
// Спека: 08-promotion.yaml:261 (GET /api/advert/v3/adverts).
// Семантика v3 ≡ v2 доказана на живых данных (разведка 03.12):
// множества кампаний совпадают, ставки в копейках байт-в-байт,
// ended(null) ⟺ deleted-сентинел "2100-01-01T00:00:00+03:00".
package wb

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// v2DeletedSentinel — сентинел «кампания не удалена» в поле deleted ответа v2.
// При ended=null v3 маппер подставляет ровно это значение: байтовая
// совместимость с UPDATE существующих репозиториев (они видят строку v2).
const v2DeletedSentinel = "2100-01-01T00:00:00+03:00"

// GetV3AdvertsByIDs возвращает детали кампаний из advertIds-режима
// GET /api/advert/v3/adverts?advertIds=<CSV> — один запрос, до 50 ID
// (контракт метода: батчинг — ответственность вызывающего, >50 → ошибка).
// Ответ может содержать МЕНЬШЕ записей, чем запрошено — несуществующие ID
// молча пропускаются API, это не ошибка. next в этом режиме всегда "" и
// игнорируется (полный курсорный обход не используется: зашитый фильтр
// статусов курсора пропускает живой status=8).
// Rate limit: 5 req/sec (swagger) = 300/min, burst 5.
// НЕ помещаются в AdvertDetail (и не пишутся в БД): currency, restrictions.
func (c *Client) GetV3AdvertsByIDs(ctx context.Context, ids []int) ([]AdvertDetail, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 50 {
		return nil, fmt.Errorf("v3 advert details: %d advertIds > 50, батчите на вызывающем", len(ids))
	}
	// Demo-ключа для v3 нет: возвращаем пустой слайс без запроса.
	if c.IsDemoKey() {
		return []AdvertDetail{}, nil
	}

	idStrs := make([]string, len(ids))
	for i, id := range ids {
		idStrs[i] = fmt.Sprintf("%d", id)
	}
	params := url.Values{}
	params.Set("advertIds", strings.Join(idStrs, ","))
	path := "/api/advert/v3/adverts?" + params.Encode()

	var response V3AdvertsResponse
	err := c.Get(ctx, "get_advert_details_v3", promotionEndpoint, 300, 5, path, nil, &response)
	if err != nil {
		return nil, fmt.Errorf("v3 advert details: %w", err)
	}

	details := make([]AdvertDetail, len(response.Adverts))
	for i, a := range response.Adverts {
		details[i] = mapV3Advert(a)
	}
	return details, nil
}

// mapV3Advert преобразует v3-кампанию в канонический AdvertDetail (v2-формат).
// Все правила проверены на живых данных (разведка 03.12, 14700 пересечений):
//   - ID/Status — напрямую (status — int, живой 8 вне enum спеки);
//   - BidType: placements содержит "combined" → "unified", иначе "manual";
//   - Placements: combined покрывает оба места ({true,true});
//   - Started: null → "" (как v2-парсер в Go-string), иначе значение;
//   - Ended: null → v2-сентинел "2100-01-01T00:00:00+03:00" (байтовая
//     совместимость UPDATE), иначе значение (= v2 deleted);
//   - BidsKopecks: type="search"/"recommendations" → своё поле,
//     отсутствующий тип → 0 (как в v2), type="combined" → ОБА поля = Value.
func mapV3Advert(a V3Advert) AdvertDetail {
	hasCombined := false
	hasSearch := false
	hasRecommendations := false
	for _, p := range a.Settings.Placements {
		switch p {
		case "combined":
			hasCombined = true
		case "search":
			hasSearch = true
		case "recommendations":
			hasRecommendations = true
		}
	}

	bidType := "manual"
	if hasCombined {
		bidType = "unified"
	}

	nms := make([]AdvertNmSetting, len(a.Nms))
	for i, nm := range a.Nms {
		var bids AdvertBids
		for _, b := range nm.Bids {
			switch b.Type {
			case "search":
				bids.Search = b.Value
			case "recommendations":
				bids.Recommendations = b.Value
			case "combined":
				// Unified-кампания: v2 дублирует combined-ставку в оба поля.
				bids.Search = b.Value
				bids.Recommendations = b.Value
			}
		}
		nms[i] = AdvertNmSetting{
			NmID:        nm.NmID,
			Subject:     nm.Subject,
			BidsKopecks: bids,
		}
	}

	// started:null → "" (v2-парсер даёт то же), ended:null → сентинел v2.
	started := ""
	if a.Timestamps.Started != nil {
		started = *a.Timestamps.Started
	}
	ended := v2DeletedSentinel
	if a.Timestamps.Ended != nil {
		ended = *a.Timestamps.Ended
	}

	return AdvertDetail{
		ID:         a.AdvertID,
		BidType:    bidType,
		Status:     a.Status,
		NmSettings: nms,
		Settings: AdvertSettings{
			Name:        a.Settings.Name,
			PaymentType: a.Settings.PaymentType,
			Placements: AdvertPlacements{
				Search:          hasSearch || hasCombined,
				Recommendations: hasRecommendations || hasCombined,
			},
		},
		Timestamps: AdvertTimestamps{
			Created: a.Timestamps.Created,
			Updated: a.Timestamps.Updated,
			Started: started,
			Deleted: ended,
		},
	}
}

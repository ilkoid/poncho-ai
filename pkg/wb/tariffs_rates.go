// Package wb — тарифы на остаток: короба, монопаллеты, возврат.
//
// Хост — common-api.wildberries.ru (не seller-analytics). Ответ обёрнут:
// {"response":{"data":{...,"warehouseList":[...]}}}. ВСЕ числовые поля —
// JSON-строки, причём в одном ответе встречаются три разделителя:
// запятая ("78,2"), точка ("12.65" в pallet) и пробел-тысячи ("1 046" в
// return). Маркер отсутствия тарифа — строка "-" (только box). null в живых
// ответах не встречался. Нормализация централизована в RateValue.
package wb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	tariffsBoxPath    = "/api/v1/tariffs/box"
	tariffsPalletPath = "/api/v1/tariffs/pallet"
	tariffsReturnPath = "/api/v1/tariffs/return"
)

// RateValue — числовое поле тарифа: исходная строка + нормализованное
// значение. Raw сохраняется для аудита (в БД пишутся и raw, и numeric).
// Value == nil для "-", "", null и нераспознанных значений.
type RateValue struct {
	Raw   string
	Value *float64
	// Invalid — строка не распознана как число (не "-", не ""). Raw сохранён
	// для аудита, Value nil; downloader пишет warning в progress.
	Invalid bool
}

// UnmarshalJSON принимает строку (основной живой формат) и число
// (на случай дрейфа API). Нормализация: убрать пробелы (включая NBSP),
// заменить "," на ".", затем ParseFloat; "-"/""/null → nil.
func (v *RateValue) UnmarshalJSON(data []byte) error {
	v.Raw = ""
	v.Value = nil
	v.Invalid = false
	if len(data) == 0 || string(data) == "null" {
		return nil
	}

	raw := string(data)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		raw = s
	}
	v.Raw = raw

	norm := strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", ",", ".").Replace(raw)
	if norm == "" || norm == "-" {
		return nil
	}
	f, err := strconv.ParseFloat(norm, 64)
	if err != nil {
		// Не роняем весь ответ из-за одного поля: nil = «значения нет»,
		// Invalid = нераспознанное число (downloader предупредит в progress).
		v.Invalid = true
		return nil //nolint:nilerr // невалидное поле тарифа не должно валить декод всего ответа
	}
	v.Value = &f
	return nil
}

// Float возвращает значение или 0, если его нет.
func (v RateValue) Float() float64 {
	if v.Value == nil {
		return 0
	}
	return *v.Value
}

// ============================================================================
// Box
// ============================================================================

// TariffsBoxResponse — GET /api/v1/tariffs/box.
type TariffsBoxResponse struct {
	Response struct {
		Data TariffsBoxData `json:"data"`
	} `json:"response"`
}

// TariffsBoxData — data-блок ответа box.
type TariffsBoxData struct {
	Currency      string               `json:"currency"`
	DtNextBox     string               `json:"dtNextBox"` // "" = смена не объявлена
	DtTillMax     string               `json:"dtTillMax"`
	WarehouseList []TariffBoxWarehouse `json:"warehouseList"`
}

// TariffBoxWarehouse — тарифы одного склада для коробов.
type TariffBoxWarehouse struct {
	BoxDeliveryBase                RateValue `json:"boxDeliveryBase"`
	BoxDeliveryCoefExpr            RateValue `json:"boxDeliveryCoefExpr"`
	BoxDeliveryLiter               RateValue `json:"boxDeliveryLiter"`
	BoxDeliveryMarketplaceBase     RateValue `json:"boxDeliveryMarketplaceBase"`
	BoxDeliveryMarketplaceCoefExpr RateValue `json:"boxDeliveryMarketplaceCoefExpr"`
	BoxDeliveryMarketplaceLiter    RateValue `json:"boxDeliveryMarketplaceLiter"`
	BoxStorageBase                 RateValue `json:"boxStorageBase"`
	BoxStorageCoefExpr             RateValue `json:"boxStorageCoefExpr"`
	BoxStorageLiter                RateValue `json:"boxStorageLiter"`
	GeoName                        string    `json:"geoName"` // только у box: Россия/СНГ
	WarehouseName                  string    `json:"warehouseName"`
}

// GetTariffsBox получает тарифы для коробов на дату. date обязателен
// (YYYY-MM-DD); вне периода — 200 с пустым warehouseList, не ошибка.
//
// Лимит: 60 req/min, burst 5.
func (c *Client) GetTariffsBox(ctx context.Context, baseURL, date string, rateLimit, burst int) (*TariffsBoxResponse, error) {
	params := url.Values{}
	params.Set("date", date)

	var out TariffsBoxResponse
	err := c.Get(ctx, ToolIDTariffsBox, baseURL, rateLimit, burst, tariffsBoxPath, params, &out)
	if IsNoContent(err) {
		return &TariffsBoxResponse{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tariffs/box %s: %w", date, err)
	}
	return &out, nil
}

// ============================================================================
// Pallet
// ============================================================================

// TariffsPalletResponse — GET /api/v1/tariffs/pallet.
type TariffsPalletResponse struct {
	Response struct {
		Data TariffsPalletData `json:"data"`
	} `json:"response"`
}

// TariffsPalletData — data-блок ответа pallet.
type TariffsPalletData struct {
	Currency      string                  `json:"currency"`
	DtNextPallet  string                  `json:"dtNextPallet"`
	DtTillMax     string                  `json:"dtTillMax"`
	WarehouseList []TariffPalletWarehouse `json:"warehouseList"`
}

// TariffPalletWarehouse — тарифы одного склада для монопаллет.
type TariffPalletWarehouse struct {
	PalletDeliveryExpr       RateValue `json:"palletDeliveryExpr"`
	PalletDeliveryValueBase  RateValue `json:"palletDeliveryValueBase"`
	PalletDeliveryValueLiter RateValue `json:"palletDeliveryValueLiter"`
	PalletStorageExpr        RateValue `json:"palletStorageExpr"`
	PalletStorageValueExpr   RateValue `json:"palletStorageValueExpr"` // живой формат — точка
	WarehouseName            string    `json:"warehouseName"`
}

// GetTariffsPallet получает тарифы для монопаллет на дату.
//
// Лимит: 60 req/min, burst 5.
func (c *Client) GetTariffsPallet(ctx context.Context, baseURL, date string, rateLimit, burst int) (*TariffsPalletResponse, error) {
	params := url.Values{}
	params.Set("date", date)

	var out TariffsPalletResponse
	err := c.Get(ctx, ToolIDTariffsPallet, baseURL, rateLimit, burst, tariffsPalletPath, params, &out)
	if IsNoContent(err) {
		return &TariffsPalletResponse{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tariffs/pallet %s: %w", date, err)
	}
	return &out, nil
}

// ============================================================================
// Return
// ============================================================================

// TariffsReturnResponse — GET /api/v1/tariffs/return. Поля dtTillMax в схеме
// НЕТ (живой ответ подтвердил).
type TariffsReturnResponse struct {
	Response struct {
		Data TariffsReturnData `json:"data"`
	} `json:"response"`
}

// TariffsReturnData — data-блок ответа return.
type TariffsReturnData struct {
	Currency              string                  `json:"currency"`
	DtNextDeliveryDumpKgt string                  `json:"dtNextDeliveryDumpKgt"`
	DtNextDeliveryDumpSrg string                  `json:"dtNextDeliveryDumpSrg"`
	DtNextDeliveryDumpSup string                  `json:"dtNextDeliveryDumpSup"`
	WarehouseList         []TariffReturnWarehouse `json:"warehouseList"`
}

// TariffReturnWarehouse — тарифы возврата одного склада. Строка
// «Базовые тарифы» — НЕ склад, а тариф по умолчанию (is_baseline в БД).
type TariffReturnWarehouse struct {
	DeliveryDumpKgtOfficeBase   RateValue `json:"deliveryDumpKgtOfficeBase"`
	DeliveryDumpKgtOfficeLiter  RateValue `json:"deliveryDumpKgtOfficeLiter"`
	DeliveryDumpKgtReturnExpr   RateValue `json:"deliveryDumpKgtReturnExpr"`
	DeliveryDumpSrgOfficeExpr   RateValue `json:"deliveryDumpSrgOfficeExpr"`
	DeliveryDumpSrgReturnExpr   RateValue `json:"deliveryDumpSrgReturnExpr"`
	DeliveryDumpSupCourierBase  RateValue `json:"deliveryDumpSupCourierBase"`
	DeliveryDumpSupCourierLiter RateValue `json:"deliveryDumpSupCourierLiter"`
	DeliveryDumpSupOfficeBase   RateValue `json:"deliveryDumpSupOfficeBase"`
	DeliveryDumpSupOfficeLiter  RateValue `json:"deliveryDumpSupOfficeLiter"`
	DeliveryDumpSupReturnExpr   RateValue `json:"deliveryDumpSupReturnExpr"`
	WarehouseName               string    `json:"warehouseName"`
}

// GetTariffsReturn получает тарифы на возврат на дату.
//
// Лимит: 60 req/min, burst 5.
func (c *Client) GetTariffsReturn(ctx context.Context, baseURL, date string, rateLimit, burst int) (*TariffsReturnResponse, error) {
	params := url.Values{}
	params.Set("date", date)

	var out TariffsReturnResponse
	err := c.Get(ctx, ToolIDTariffsReturn, baseURL, rateLimit, burst, tariffsReturnPath, params, &out)
	if IsNoContent(err) {
		return &TariffsReturnResponse{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tariffs/return %s: %w", date, err)
	}
	return &out, nil
}

// html.go — сборка самодостаточного HTML-дашборда.
//
// Один файл: данные payload JSON (script#payload), стили и приложение (web/).
// Внешних зависимостей нет (echarts не нужен: распределения — CSS-бары),
// фото — прямыми ссылками на CDN WB (в файл не встраиваются). Паттерн и
// токены — как у size-availability-report: обычные {{…}} не используются,
// потому что app.js содержит template-литералы JS.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed web/index.tmpl.html
var indexTmpl []byte

//go:embed web/app.js
var appJS []byte

//go:embed web/style.css
var styleCSS []byte

// Токены-плейсхолдеры в web/index.tmpl.html.
const (
	tokPayload    = "/*__PAYLOAD_JSON__*/"
	tokApp        = "/*__APP_JS__*/"
	tokStyle      = "/*__STYLE_CSS__*/"
	tokGlossary   = "__GLOSSARY_HTML__"
	tokAvail      = "__AVAILABILITY_HTML__"
	tokSummary    = "__SUMMARY_HTML__"
	tokStock      = "__STOCKVALUE_HTML__"
	tokDisclaimer = "__DISCLAIMER__"
	tokMethod     = "__METHOD_HTML__"
)

// loadPayload — оркестрация чтения: срез → фото → payload (сводка в Go).
func loadPayload(ctx context.Context, db *pgxpool.Pool, cfg *Config) (*payload, error) {
	snapshotDate, rows, err := loadSnapshot(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("срез %s пуст — card-early-diagnostics ещё не собрал вотчлист", snapshotDate)
	}

	nmIDs := make([]int64, len(rows))
	for i := range rows {
		nmIDs[i] = rows[i].NmID
	}
	photos, err := loadPhotos(ctx, db, nmIDs)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if p, ok := photos[rows[i].NmID]; ok {
			rows[i].PhotoTM = p.Thumb
			rows[i].PhotoBig = p.Big
		}
	}

	// Промо и поиск — enrich тултипа (ошибки не фатальны: подсказка деградирует
	// до н/д, отчёт в целом не валится).
	promoFrom := time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	if promoViews, err := loadPromoViews(ctx, db, nmIDs, promoFrom); err == nil {
		for i := range rows {
			if v, ok := promoViews[rows[i].NmID]; ok {
				vv := v
				rows[i].PromoViews = &vv
			}
		}
	} else {
		log.Printf("WARN: промо-показы недоступны (%v) — в подсказке будет н/д", err)
	}
	if sv, err := loadSearchVis(ctx, db, nmIDs); err == nil {
		for i := range rows {
			if v, ok := sv[rows[i].NmID]; ok {
				vis, top, avg := v.Visibility, v.Top100, v.AvgPos
				rows[i].SearchVis, rows[i].SearchTop, rows[i].SearchAvg = &vis, &top, &avg
			}
		}
	} else {
		log.Printf("WARN: видимость поиска недоступна (%v) — в подсказке будет н/д", err)
	}
	return buildPayload(rows, snapshotDate, cfg.Storage.DisplayDB(), cfg), nil
}

// exportHTML собирает дашборд и пишет его по path (папка создаётся).
// Возвращает размер файла.
func exportHTML(p *payload, path string, cfg *Config) (int64, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return 0, fmt.Errorf("payload json: %w", err)
	}
	// «</» внутри JSON-строк → «<\/»: иначе преждевременный </script>.
	// Вне строковых литералов «</» в JSON не встречается, замена безопасна.
	data = bytes.ReplaceAll(data, []byte("</"), []byte(`<\/`))

	out := string(indexTmpl)
	for tok, val := range map[string]string{
		tokPayload:    string(data),
		tokApp:        string(appJS),
		tokStyle:      string(styleCSS),
		tokGlossary:   glossaryHTML(p, cfg),
		tokAvail:      availabilityHTML(p),
		tokSummary:    summaryHTML(p),
		tokStock:      stockValueHTML(p),
		tokDisclaimer: htmlEsc(availabilityDisclaimer()),
		tokMethod:     methodHTML(p),
	} {
		if !strings.Contains(out, tok) {
			return 0, fmt.Errorf("шаблон не содержит токен %s", tok)
		}
		out = strings.Replace(out, tok, val, 1)
	}

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, fmt.Errorf("папка %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		return 0, fmt.Errorf("запись %s: %w", path, err)
	}
	return int64(len(out)), nil
}

func htmlEsc(s string) string { return html.EscapeString(s) }

// glossaryHTML — HTML выезжающей панели «Глоссарий» (секции glossarySections).
func glossaryHTML(p *payload, cfg *Config) string {
	var b strings.Builder
	for _, sec := range glossarySections(p.Cols, cfg, p.Meta.SlowOnly) {
		b.WriteString(`<section class="g-sec"><h3>`)
		b.WriteString(htmlEsc(sec.Title))
		b.WriteString(`</h3>`)
		for _, it := range sec.Items {
			b.WriteString(`<div class="g-item"><div class="g-term">`)
			if it.Cls != "" {
				b.WriteString(`<span class="sw sw-` + it.Cls + `"></span>`)
			}
			b.WriteString(htmlEsc(it.Term))
			b.WriteString(`</div><div class="g-def">`)
			b.WriteString(htmlEsc(it.Def))
			b.WriteString(`</div></div>`)
		}
		b.WriteString(`</section>`)
	}
	return b.String()
}

// availabilityHTML — секция «Оценка WB»: официальная классификация
// «Доступность товара» с разведением «от WB дословно» и «наша расшифровка»
// + счётчики категорий в срезе.
func availabilityHTML(p *payload) string {
	var b strings.Builder
	for _, c := range availabilityCategories {
		n := p.Meta.Availability[c.code]
		b.WriteString(`<tr>`)
		b.WriteString(`<td class="mono">` + htmlEsc(c.code) + `</td>`)
		b.WriteString(`<td class="wb-official">` + htmlEsc(c.official) + `</td>`)
		b.WriteString(`<td>` + htmlEsc(c.plain) + `</td>`)
		b.WriteString(`<td class="muted">` + htmlEsc(c.effect) + `</td>`)
		b.WriteString(`<td class="num">` + fmtIntRu(n) + `</td>`)
		b.WriteString(`</tr>`)
	}
	return b.String()
}

// summaryHTML — статичная сводка среза (эквивалент листа «Сводка» xlsx):
// счётчики и перцентили остатков по ВСЕМУ срезу (не фильтрованной выборке).
func summaryHTML(p *payload) string {
	c := p.Meta.Counts
	row := func(label string, v int) string {
		return `<tr><td>` + htmlEsc(label) + `</td><td class="num">` + fmtIntRu(v) + `</td></tr>`
	}
	var b strings.Builder
	b.WriteString(row("Всего в вотчлисте", c.Total))
	b.WriteString(row("Приоритет P1 (значимый остаток / критическая ошибка)", c.P1))
	b.WriteString(row("Приоритет P2 (стандартная диагностика)", c.P2))
	b.WriteString(row("Приоритет P3 (данных воронки нет — наблюдение)", c.P3))
	b.WriteString(row("Дней без заказов 3–4", c.Days34))
	b.WriteString(row("Дней без заказов 5–6 (повторная оценка)", c.Days56))
	b.WriteString(row("Дней без заказов 7+ (эскалация)", c.Days7))
	b.WriteString(row("Скрыты из каталога WB (isShadowed)", c.Shadowed))
	b.WriteString(row("Без открытий за 7 дней (не видны)", c.NoVis))
	if !p.Meta.SlowOnly {
		// Счётчики полного режима: в slow-start-only вырождены (семаудит kb/24, С4ii).
		b.WriteString(row("Медленный старт: не разогналась, заказов ≤2 за жизнь", c.Slow))
		b.WriteString(row("Остановка продаж: разгонялась, тишина ≥3 дней (stall)", c.Stall))
		b.WriteString(row("Продажи не начались (pre_sales, info)", c.Pre))
		b.WriteString(row("Риск ранней распродажи (запас меньше горизонта)", c.FastSell))
	}
	return b.String()
}

// stockValueHTML — перцентили «Держит ₽ WB» (главный денежной показатель,
// решение 29.11; данные для утверждения порога P1 «значимый остаток» —
// решение ОЭК+ДУА).
func stockValueHTML(p *payload) string {
	sv := p.Meta.StockValue
	if sv.N == 0 {
		return `<tr><td colspan="2" class="muted">«Держит ₽ WB»: данных нет (н/д)</td></tr>`
	}
	row := func(label string, v int64) string {
		return `<tr><td>` + htmlEsc(label) + `</td><td class="num">` + fmtRub(v) + `</td></tr>`
	}
	var b strings.Builder
	b.WriteString(row("Медиана (P50)", sv.P50))
	b.WriteString(row("P75", sv.P75))
	b.WriteString(row("P90", sv.P90))
	b.WriteString(row("Максимум", sv.Max))
	b.WriteString(row("Сумма вотчлиста", sv.Sum))
	return b.String()
}

// methodHTML — «Методика» в подвале: что это за отчёт и чем НЕ является.
func methodHTML(p *payload) string {
	mode := "полный режим: медленный старт + остановка продаж"
	if p.Meta.SlowOnly {
		mode = "режим slow-start-only (пилот ОЭК): собираются только карточки медленного старта, stall не собирается"
	}
	lines := []string{
		"Ежедневный срез утилитой card-early-diagnostics (analytical.card_health_daily, идемпотентный DELETE+INSERT, retention 90 дней); этот дашборд — только чтение последнего среза, новых расчётов не вводит: семантика и пороги подсветки перенесены из утилиты-источника.",
		"Популяция (v2.0): карточки по критериям гендира (нет заказов N полных дней с начала продаж), только живой FBO-остаток при целом ряде ≥51% размеров карточки WB (правило FBO 29.11 — периметр продавца вырезан), " + mode + ".",
		"«н/д ≠ 0»: NULL = данных нет (воронка/оценки не покрыли карточку), ноль всегда фактический.",
		"Выкуп = 100×выкуп/(выкуп+отмена) — доля среди ЗАВЕРШЁННЫХ заказов за 14д; гард ≥50 заказов, ниже — н/д.",
		"Фото грузятся прямыми ссылками с CDN WB (public.card_photos): для показа нужен интернет; офлайн-копия дашборда показывает всё, кроме миниатюр.",
		"Приоритет P1 = значимый остаток («Держит ₽ WB» ≥ " + fmtRub(p.Meta.Thresholds.P1StockValueRub) + ", временный порог до утверждения ОЭК+ДУА) ИЛИ критическая ошибка; P3 — «мало данных», не «норма».",
		"Денежные колонки не смешивать: «Держит ₽ WB» — периметр маркетплейса (главный); «Остаток ₽ розн.» — весь товар артикула по товарному отчёту (диагностическая) — не суммировать и не делить между собой.",
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(`<p>`)
		b.WriteString(htmlEsc(l))
		b.WriteString(`</p>`)
	}
	return b.String()
}

// fmtIntRu — целое с тонкими пробелами (ru-RU), без зависимости от локали рендера.
func fmtIntRu(v int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := fmt.Sprintf("%d", v)
	var b []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			b = append(b, 0xE2, 0x80, 0x89) // U+2009 thin space
		}
		b = append(b, s[i])
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// Package domain holds the rules of demand planning: sales history by product
// and region, its cleaning, the forecasting methods, plans with overrides and
// the measurement of their accuracy. It knows nothing about HTTP.
package domain

import (
	"strings"
	"time"

	"zenvosoft.com/demand-forecasting-tool/internal/platform/audit"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/store"
)

// Plan states.
const (
	PlanDraft    = "draft"
	PlanReleased = "released"
)

// Settings are the rules of new plans. There is one record.
type Settings struct {
	store.Meta
	Rules
	Horizon int     `json:"horizon"` // months to forecast
	Limit   float64 `json:"limit"`   // WAPE in percent above which a forecast needs a look
}

func defaults() Settings {
	return Settings{Rules: Rules{Lag: 2, Tests: 6, Window: 3}, Horizon: 12, Limit: 40}
}

// Product is something that is sold.
type Product struct {
	store.Meta
	Code   string  `json:"code"`
	Name   string  `json:"name"`
	Family string  `json:"family"`
	Unit   string  `json:"unit"`
	Price  float64 `json:"price"`   // adds up products that have different units
	FromID int64   `json:"from_id"` // product whose history stands in for the time before
	Share  float64 `json:"share"`   // percent of that history
	Active bool    `json:"active"`
}

// Label is the code and name.
func (p Product) Label() string { return p.Code + " " + p.Name }

// Region is a sales area.
type Region struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Sale is the quantity of one product in one region and month.
type Sale struct {
	store.Meta
	ProductID int64   `json:"product_id"`
	RegionID  int64   `json:"region_id"`
	Month     Month   `json:"month"`
	Qty       float64 `json:"qty"`
	Corrected bool    `json:"corrected"`
	Clean     float64 `json:"clean"` // what demand would have been without the special case
	Reason    string  `json:"reason"`
}

// Event lifts or lowers demand for a while: a promotion, a price change, a new
// listing.
type Event struct {
	store.Meta
	Name      string  `json:"name"`
	ProductID int64   `json:"product_id"`
	RegionID  int64   `json:"region_id"` // 0 = all regions
	From      Month   `json:"from"`
	To        Month   `json:"to"`
	Percent   float64 `json:"percent"` // change of normal demand
}

// Hits reports whether the event works on a product in a region and month.
func (e Event) Hits(product, region int64, m Month) bool {
	return e.ProductID == product && (e.RegionID == 0 || e.RegionID == region) && e.From <= m && m <= e.To
}

// Plan is a forecast of all products and regions, made at the end of a month.
type Plan struct {
	store.Meta
	Rules
	Base       Month     `json:"base"` // last month of sales that was known
	Horizon    int       `json:"horizon"`
	Status     string    `json:"status"`
	Note       string    `json:"note"`
	CountedAt  time.Time `json:"counted_at"` // last calculation
	ReleasedAt time.Time `json:"released_at"`
	ReleasedBy string    `json:"released_by"`
}

// Months lists the months that the plan forecasts.
func (p Plan) Months() []Month {
	out := make([]Month, p.Horizon)
	for i := range out {
		out[i] = p.Base.Add(i + 1)
	}
	return out
}

// Draft reports whether the plan can still be changed.
func (p Plan) Draft() bool { return p.Status == PlanDraft }

// Hindsight reports whether the plan was calculated after its first months
// were already over. Such a plan says little about real accuracy.
func (p Plan) Hindsight() bool {
	return Month(p.CreatedAt.Local().Format("2006-01")) > p.Base.Add(2)
}

// StatusText is the state in words.
func (p Plan) StatusText() string {
	if p.Draft() {
		return "Draft"
	}
	return "Released"
}

// StatusKind is the badge colour.
func (p Plan) StatusKind() string {
	if p.Draft() {
		return "info"
	}
	return "good"
}

// Line is the forecast of one product in one region.
type Line struct {
	store.Meta
	PlanID    int64     `json:"plan_id"`
	ProductID int64     `json:"product_id"`
	RegionID  int64     `json:"region_id"`
	ByHand    bool      `json:"by_hand"` // the method was chosen by a person
	Model     Model     `json:"model"`
	Scores    []Score   `json:"scores"`
	Best      Score     `json:"best"`
	Base      []float64 `json:"base"`   // calculated by the method
	Uplift    []float64 `json:"uplift"` // from events
	Last      float64   `json:"last"`   // clean sales of the base month, the yardstick of a naive forecast
	Span      int       `json:"span"`   // months of history
	Gaps      int       `json:"gaps"`   // months without a sales line, counted as 0
	Quiet     int       `json:"quiet"`  // months without sales at the end of the history
}

// Statistic is the calculated forecast with events, without overrides.
func (l Line) Statistic(i int) float64 {
	if i < 0 || i >= len(l.Base) {
		return 0
	}
	return max(0, l.Base[i]+l.Uplift[i])
}

// Override replaces the forecast of one month.
type Override struct {
	store.Meta
	PlanID int64   `json:"plan_id"`
	LineID int64   `json:"line_id"`
	Month  Month   `json:"month"`
	Qty    float64 `json:"qty"`
	Reason string  `json:"reason"`
	By     string  `json:"by"`
}

// Service holds the tables and applies the rules.
type Service struct {
	db  *store.DB
	log *audit.Log

	settings  *store.Table[Settings, *Settings]
	products  *store.Table[Product, *Product]
	regions   *store.Table[Region, *Region]
	sales     *store.Table[Sale, *Sale]
	events    *store.Table[Event, *Event]
	plans     *store.Table[Plan, *Plan]
	lines     *store.Table[Line, *Line]
	overrides *store.Table[Override, *Override]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:  store.NewTable[Settings](db, "settings"),
		products:  store.NewTable[Product](db, "products"),
		regions:   store.NewTable[Region](db, "regions"),
		sales:     store.NewTable[Sale](db, "sales"),
		events:    store.NewTable[Event](db, "events"),
		plans:     store.NewTable[Plan](db, "plans"),
		lines:     store.NewTable[Line](db, "plan_lines"),
		overrides: store.NewTable[Override](db, "overrides"),
	}
}

func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func has(text, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

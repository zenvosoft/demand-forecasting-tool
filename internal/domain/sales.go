package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/demand-forecasting-tool/internal/platform/audit"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/fault"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/store"
)

func (s *Service) current(tx *store.Tx) Settings {
	if x, ok := s.settings.First(tx, func(Settings) bool { return true }); ok {
		return x
	}
	return defaults()
}

// Settings returns the rules for new plans.
func (s *Service) Settings() (Settings, error) {
	var out Settings
	err := s.db.View(func(tx *store.Tx) error {
		out = s.current(tx)
		return nil
	})
	return out, err
}

// SaveSettings changes the rules for new plans.
func (s *Service) SaveSettings(actor string, in Settings) error {
	if in.Lag > in.Horizon {
		return fault.Invalid("lag", "The lead time cannot be longer than the horizon.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		old := s.current(tx)
		in.Meta = old.Meta
		save := s.settings.Update
		if old.ID == 0 {
			save = s.settings.Insert
		}
		if err := save(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "settings", in.ID, fmt.Sprintf("lead time %d, test %d months, average %d months, horizon %d, limit %g%%", in.Lag, in.Tests, in.Window, in.Horizon, in.Limit))
	})
}

// Products lists products by code.
func (s *Service) Products(q, family string, activeOnly bool) ([]Product, error) {
	var out []Product
	err := s.db.View(func(tx *store.Tx) error {
		out = s.products.List(tx, func(p Product) bool {
			return has(p.Label(), q) && (family == "" || p.Family == family) && (p.Active || !activeOnly)
		})
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// Families lists the product families in use.
func (s *Service) Families() ([]string, error) {
	list, err := s.Products("", "", false)
	seen, out := map[string]bool{}, []string{}
	for _, p := range list {
		if p.Family != "" && !seen[p.Family] {
			seen[p.Family] = true
			out = append(out, p.Family)
		}
	}
	sort.Strings(out)
	return out, err
}

// ProductByID returns one product.
func (s *Service) ProductByID(id int64) (Product, error) {
	var p Product
	err := s.db.View(func(tx *store.Tx) (err error) {
		p, err = s.products.Get(tx, id)
		return err
	})
	return p, err
}

func (s *Service) putProduct(tx *store.Tx, actor string, in Product) error {
	if _, dup := s.products.First(tx, func(p Product) bool { return p.Code == in.Code && p.ID != in.ID }); dup {
		return fault.Invalid("code", "There is already a product with the code %s.", in.Code)
	}
	if in.FromID != 0 {
		from, err := s.products.Get(tx, in.FromID)
		if err != nil {
			return err
		}
		if from.ID == in.ID || from.FromID != 0 {
			return fault.Invalid("from_id", "%s cannot stand in: choose another product with a history of its own.", from.Label())
		}
		if in.Share <= 0 {
			return fault.Invalid("share", "Say how much of the history of %s counts, for example 100 %%.", from.Code)
		}
		if n := s.products.Count(tx, func(p Product) bool { return p.FromID == in.ID && in.ID != 0 }); n > 0 {
			return fault.Invalid("from_id", "The history of this product stands in for another one, so it cannot borrow a history itself.")
		}
	} else {
		in.Share = 0
	}
	if in.ID == 0 {
		if err := s.products.Insert(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "created", "product", in.ID, in.Label())
	}
	old, err := s.products.Get(tx, in.ID)
	if err != nil {
		return err
	}
	in.Meta = old.Meta
	if err := s.products.Update(tx, &in); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "changed", "product", in.ID, fmt.Sprintf("%s, price %g, in use %t", in.Label(), in.Price, in.Active))
}

// SaveProduct adds a product (ID 0) or changes one.
func (s *Service) SaveProduct(actor string, in Product) error {
	in.Code = code(in.Code)
	return s.db.Update(func(tx *store.Tx) error { return s.putProduct(tx, actor, in) })
}

// ImportProducts adds or changes products by code, all or none. A borrowed
// history and the use of known products stay as they are.
func (s *Service) ImportProducts(actor string, list []Product) (added, changed int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		for _, in := range list {
			in.Code, in.Active = code(in.Code), true
			if old, ok := s.products.First(tx, func(p Product) bool { return p.Code == in.Code }); ok {
				in.Meta, in.FromID, in.Share, in.Active = old.Meta, old.FromID, old.Share, old.Active
				changed++
			} else {
				added++
			}
			if err := s.putProduct(tx, actor, in); err != nil {
				return err
			}
		}
		return nil
	})
	return added, changed, err
}

// Regions lists regions by code.
func (s *Service) Regions(activeOnly bool) ([]Region, error) {
	var out []Region
	err := s.db.View(func(tx *store.Tx) error {
		out = s.regions.List(tx, func(r Region) bool { return r.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// RegionByID returns one region.
func (s *Service) RegionByID(id int64) (Region, error) {
	var r Region
	err := s.db.View(func(tx *store.Tx) (err error) {
		r, err = s.regions.Get(tx, id)
		return err
	})
	return r, err
}

// SaveRegion adds a region (ID 0) or changes one.
func (s *Service) SaveRegion(actor string, in Region) error {
	in.Code = code(in.Code)
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.regions.First(tx, func(r Region) bool { return r.Code == in.Code && r.ID != in.ID }); dup {
			return fault.Invalid("code", "There is already a region with the code %s.", in.Code)
		}
		if in.ID == 0 {
			if err := s.regions.Insert(tx, &in); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "created", "region", in.ID, in.Code+" "+in.Name)
		}
		old, err := s.regions.Get(tx, in.ID)
		if err != nil {
			return err
		}
		in.Meta = old.Meta
		if err := s.regions.Update(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "region", in.ID, fmt.Sprintf("%s %s, in use %t", in.Code, in.Name, in.Active))
	})
}

// key names a series.
type key struct{ product, region int64 }

// book is the sales history in a form that is quick to read.
type book struct {
	sales  map[key]map[Month]Sale
	events map[int64][]Event // by product
	last   Month             // newest month with any sales line
}

func (s *Service) book(tx *store.Tx) book {
	b := book{sales: map[key]map[Month]Sale{}, events: map[int64][]Event{}}
	for _, x := range s.sales.List(tx, nil) {
		k := key{x.ProductID, x.RegionID}
		if b.sales[k] == nil {
			b.sales[k] = map[Month]Sale{}
		}
		b.sales[k][x.Month] = x
		b.last = max(b.last, x.Month)
	}
	for _, e := range s.events.List(tx, nil) {
		b.events[e.ProductID] = append(b.events[e.ProductID], e)
	}
	return b
}

// uplift adds up the events of a month in percent.
func (b book) uplift(k key, m Month) float64 {
	sum := 0.0
	for _, e := range b.events[k.product] {
		if e.Hits(k.product, k.region, m) {
			sum += e.Percent
		}
	}
	return max(-95, sum)
}

// clean is the demand without special effects: the corrected quantity if a
// person entered one, or else sales ÷ (1 + uplift of the events).
func (b book) clean(k key, m Month) float64 {
	x := b.sales[k][m]
	if x.Corrected {
		return x.Clean
	}
	return x.Qty / (1 + b.uplift(k, m)/100)
}

// Point is one month of a series.
type Point struct {
	Month    Month
	Sold     float64
	Clean    float64
	Uplift   float64
	Loaded   bool // there is a sales line
	Sale     Sale
	Borrowed bool // comes from the product that stands in
}

// series returns the history up to a month. Months without a line count as 0.
func (b book) series(p Product, region int64, upTo Month) []Point {
	own := key{p.ID, region}
	from := key{p.FromID, region}
	first, ownFirst := Month(""), Month("")
	for m := range b.sales[own] {
		if m <= upTo && (ownFirst == "" || m < ownFirst) {
			ownFirst = m
		}
	}
	first = ownFirst
	if p.FromID != 0 {
		for m := range b.sales[from] {
			if m <= upTo && (first == "" || m < first) {
				first = m
			}
		}
	}
	if first == "" {
		return nil
	}
	out := make([]Point, 0, upTo.Since(first)+1)
	for m := first; m <= upTo; m = m.Add(1) {
		if p.FromID != 0 && (ownFirst == "" || m < ownFirst) {
			_, ok := b.sales[from][m]
			v := b.clean(from, m) * p.Share / 100
			out = append(out, Point{Month: m, Sold: v, Clean: v, Loaded: ok, Borrowed: true})
			continue
		}
		x, ok := b.sales[own][m]
		out = append(out, Point{Month: m, Sold: x.Qty, Clean: b.clean(own, m), Uplift: b.uplift(own, m), Loaded: ok, Sale: x})
	}
	return out
}

// SaleInput is one line of sales data.
type SaleInput struct {
	Product, Region string
	Month           Month
	Qty             float64
}

// Loaded says what an import did.
type Loaded struct {
	Added, Changed, Same, Dropped int // Dropped = corrections that no longer fit
}

func (s *Service) putSale(tx *store.Tx, k key, m Month, qty float64, sum *Loaded, known map[key]map[Month]Sale) error {
	x, ok := known[k][m]
	switch {
	case !ok:
		x = Sale{ProductID: k.product, RegionID: k.region, Month: m, Qty: qty}
		sum.Added++
		if err := s.sales.Insert(tx, &x); err != nil {
			return err
		}
	case x.Qty == qty:
		sum.Same++
		return nil
	default:
		sum.Changed++
		x.Qty = qty
		if x.Corrected {
			x.Corrected, x.Clean, x.Reason = false, 0, ""
			sum.Dropped++
		}
		if err := s.sales.Update(tx, &x); err != nil {
			return err
		}
	}
	if known[k] == nil {
		known[k] = map[Month]Sale{}
	}
	known[k][m] = x
	return nil
}

func checkMonth(m Month) error {
	if m >= ThisMonth() {
		return fault.Invalid("month", "%s is not over yet. Load complete months only.", m.Text())
	}
	return nil
}

// ImportSales adds sales or replaces the quantity of known months, all lines
// or none. A line that occurs twice is refused, because it is not clear which
// one is right.
func (s *Service) ImportSales(actor string, list []SaleInput) (Loaded, error) {
	var sum Loaded
	err := s.db.Update(func(tx *store.Tx) error {
		products, regions := map[string]int64{}, map[string]int64{}
		for _, p := range s.products.List(tx, nil) {
			products[p.Code] = p.ID
		}
		for _, r := range s.regions.List(tx, nil) {
			regions[r.Code] = r.ID
		}
		known, seen := s.book(tx).sales, map[string]bool{}
		for i, x := range list {
			k := key{products[code(x.Product)], regions[code(x.Region)]}
			if k.product == 0 {
				return fault.Invalid("data", "Sales line %d: there is no product with the code %s.", i+1, code(x.Product))
			}
			if k.region == 0 {
				return fault.Invalid("data", "Sales line %d: there is no region with the code %s.", i+1, code(x.Region))
			}
			if err := checkMonth(x.Month); err != nil {
				return fault.Invalid("data", "Sales line %d: %s", i+1, err.Error())
			}
			id := fmt.Sprint(k, x.Month)
			if seen[id] {
				return fault.Invalid("data", "Sales line %d: %s in %s for %s occurs twice.", i+1, code(x.Product), code(x.Region), x.Month.Text())
			}
			seen[id] = true
			if err := s.putSale(tx, k, x.Month, x.Qty, &sum, known); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, "imported", "sales", 0, fmt.Sprintf("%d new, %d changed, %d the same", sum.Added, sum.Changed, sum.Same))
	})
	return sum, err
}

// Series is the page of one product in one region.
type Series struct {
	Product Product
	From    Product // stands in for the time before
	Region  Region
	Points  []Point
	Events  []Event
	Last    Month // newest month with sales of any product
	History []audit.Entry
}

// SeriesOf returns the history of a product in a region.
func (s *Service) SeriesOf(productID, regionID int64) (Series, error) {
	var out Series
	err := s.db.View(func(tx *store.Tx) (err error) {
		if out.Product, err = s.products.Get(tx, productID); err != nil {
			return err
		}
		if out.Region, err = s.regions.Get(tx, regionID); err != nil {
			return err
		}
		if out.Product.FromID != 0 {
			out.From, _ = s.products.Get(tx, out.Product.FromID)
		}
		b := s.book(tx)
		out.Last = b.last
		out.Points = b.series(out.Product, regionID, b.last)
		out.Events = s.events.List(tx, func(e Event) bool {
			return e.ProductID == productID && (e.RegionID == 0 || e.RegionID == regionID)
		})
		for _, e := range s.log.For(tx, "sales of product", productID) {
			out.History = append(out.History, e)
		}
		return nil
	})
	return out, err
}

func (s *Service) seriesEnds(tx *store.Tx, k key) (Product, Region, error) {
	p, err := s.products.Get(tx, k.product)
	if err != nil {
		return p, Region{}, err
	}
	r, err := s.regions.Get(tx, k.region)
	return p, r, err
}

// SetSale enters or changes the sales of one month by hand.
func (s *Service) SetSale(actor string, productID, regionID int64, m Month, qty float64) error {
	return s.db.Update(func(tx *store.Tx) error {
		k := key{productID, regionID}
		_, r, err := s.seriesEnds(tx, k)
		if err != nil {
			return err
		}
		if err := checkMonth(m); err != nil {
			return err
		}
		var sum Loaded
		if err := s.putSale(tx, k, m, qty, &sum, s.book(tx).sales); err != nil {
			return err
		}
		if sum.Same > 0 {
			return fault.Invalid("qty", "%s already has this quantity.", m.Text())
		}
		return s.log.Add(tx, actor, "sales entered", "sales of product", productID, fmt.Sprintf("%s, %s: %g", r.Code, m, qty))
	})
}

// Correct replaces the sales of a month for the calculation, for example after
// an empty shelf or a one-time order. The real sales stay. remove takes a
// correction back.
func (s *Service) Correct(actor string, productID, regionID int64, m Month, clean float64, reason string, remove bool) error {
	return s.db.Update(func(tx *store.Tx) error {
		_, r, err := s.seriesEnds(tx, key{productID, regionID})
		if err != nil {
			return err
		}
		x, ok := s.sales.First(tx, func(x Sale) bool { return x.ProductID == productID && x.RegionID == regionID && x.Month == m })
		if !ok {
			return fault.Invalid("month", "There are no sales for %s. Enter them first, 0 is possible.", m.Text())
		}
		detail := fmt.Sprintf("%s, %s: %g instead of %g, %s", r.Code, m, clean, x.Qty, reason)
		if remove {
			if !x.Corrected {
				return fault.Invalid("month", "%s has no correction.", m.Text())
			}
			clean, reason, detail = 0, "", fmt.Sprintf("%s, %s", r.Code, m)
		} else if reason == "" {
			return fault.Invalid("reason", "Say why the sales of this month are corrected.")
		}
		action := "corrected for the forecast"
		if remove {
			action = "correction removed"
		}
		x.Corrected, x.Clean, x.Reason = !remove, clean, reason
		if err := s.sales.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "sales of product", productID, detail)
	})
}

// SalesRow is one series in the overview of sales.
type SalesRow struct {
	Product Product
	Region  Region
	Months  []Point // the months of the grid
	Sum     float64
	Before  float64 // same months one year before
	Missing int     // months of the grid without a line
}

// Growth is the change against the year before in percent; ok is false when
// there is nothing to compare with.
func (r SalesRow) Growth() float64 { return share(r.Sum-r.Before, r.Before) * 100 }

// Grid is the overview of sales.
type Grid struct {
	Months []Month
	Rows   []SalesRow
	Last   Month
}

// SalesGrid shows twelve months of sales up to a month ("" = the newest).
func (s *Service) SalesGrid(q, family string, regionID int64, to Month) (Grid, error) {
	var g Grid
	err := s.db.View(func(tx *store.Tx) error {
		b := s.book(tx)
		g.Last = b.last
		if to == "" {
			to = b.last
		}
		if to == "" {
			return nil
		}
		for i := -11; i <= 0; i++ {
			g.Months = append(g.Months, to.Add(i))
		}
		for k, sales := range b.sales {
			if regionID != 0 && k.region != regionID {
				continue
			}
			p, r, err := s.seriesEnds(tx, k)
			if err != nil {
				return err
			}
			if !has(p.Label(), q) || family != "" && p.Family != family {
				continue
			}
			row := SalesRow{Product: p, Region: r}
			for _, m := range g.Months {
				x, ok := sales[m]
				row.Months = append(row.Months, Point{Month: m, Sold: x.Qty, Loaded: ok, Sale: x})
				row.Sum += x.Qty
				row.Before += sales[m.Add(-12)].Qty
				if !ok {
					row.Missing++
				}
			}
			g.Rows = append(g.Rows, row)
		}
		return nil
	})
	sort.Slice(g.Rows, func(a, b int) bool {
		x, y := g.Rows[a], g.Rows[b]
		if x.Product.Code != y.Product.Code {
			return x.Product.Code < y.Product.Code
		}
		return x.Region.Code < y.Region.Code
	})
	return g, err
}

// SaleRow is one sales record for the export.
type SaleRow struct {
	Sale
	Product, Region string
}

// AllSales lists every sales record by product, region and month.
func (s *Service) AllSales() ([]SaleRow, error) {
	var out []SaleRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, x := range s.sales.List(tx, nil) {
			p, r, err := s.seriesEnds(tx, key{x.ProductID, x.RegionID})
			if err != nil {
				return err
			}
			out = append(out, SaleRow{Sale: x, Product: p.Code, Region: r.Code})
		}
		return nil
	})
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if x.Product != y.Product {
			return x.Product < y.Product
		}
		if x.Region != y.Region {
			return x.Region < y.Region
		}
		return x.Month < y.Month
	})
	return out, err
}

// EventRow is an event with its product and region.
type EventRow struct {
	Event
	Product Product
	Region  string
}

// When says whether the event is over, running or to come.
func (e EventRow) When() string {
	now := ThisMonth()
	switch {
	case e.To < now:
		return "Over"
	case e.From > now:
		return "To come"
	}
	return "Running"
}

// Events lists events, newest first.
func (s *Service) Events() ([]EventRow, error) {
	var out []EventRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, e := range s.events.List(tx, nil) {
			r := EventRow{Event: e, Region: "All regions"}
			r.Product, _ = s.products.Get(tx, e.ProductID)
			if x, err := s.regions.Get(tx, e.RegionID); err == nil {
				r.Region = x.Name
			}
			out = append(out, r)
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].From > out[b].From })
	return out, err
}

// EventByID returns one event.
func (s *Service) EventByID(id int64) (Event, error) {
	var e Event
	err := s.db.View(func(tx *store.Tx) (err error) {
		e, err = s.events.Get(tx, id)
		return err
	})
	return e, err
}

// SaveEvent adds an event (ID 0) or changes one. Plans take it in when they
// are calculated the next time.
func (s *Service) SaveEvent(actor string, in Event) error {
	if in.To < in.From {
		return fault.Invalid("to", "The last month is before the first month.")
	}
	if in.To.Since(in.From) >= 24 {
		return fault.Invalid("to", "An event lasts at most 24 months. A longer change is the new normal.")
	}
	if in.Percent == 0 {
		return fault.Invalid("percent", "An event without an effect is not needed.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.products.Get(tx, in.ProductID)
		if err != nil {
			return err
		}
		if in.RegionID != 0 {
			if _, err := s.regions.Get(tx, in.RegionID); err != nil {
				return err
			}
		}
		action, save := "created", s.events.Insert
		if in.ID != 0 {
			old, err := s.events.Get(tx, in.ID)
			if err != nil {
				return err
			}
			in.Meta = old.Meta
			action, save = "changed", s.events.Update
		}
		if err := save(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "event", in.ID, fmt.Sprintf("%s, %s, %s to %s, %+g%%", in.Name, p.Code, in.From, in.To, in.Percent))
	})
}

// DeleteEvent removes an event.
func (s *Service) DeleteEvent(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		e, err := s.events.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.events.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "deleted", "event", id, e.Name)
	})
}

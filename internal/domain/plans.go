package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/demand-forecasting-tool/internal/platform/audit"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/fault"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/store"
)

// lineFor calculates the forecast of one series, or false without history.
func (b book) lineFor(p Plan, x Product, region int64, method string) (Line, bool) {
	points := b.series(x, region, p.Base)
	if len(points) == 0 {
		return Line{}, false
	}
	l := Line{PlanID: p.ID, ProductID: x.ID, RegionID: region, ByHand: method != "", Span: len(points)}
	y := make([]float64, len(points))
	for i, pt := range points {
		y[i] = pt.Clean
		if !pt.Loaded {
			l.Gaps++
		}
		if pt.Sold > 0 {
			l.Quiet = 0
		} else {
			l.Quiet++
		}
	}
	r := Forecast(y, method, p.Rules, p.Horizon)
	l.Model, l.Scores, l.Best, l.Base, l.Last = r.Model, r.Scores, r.Best, r.Values, y[len(y)-1]
	l.ByHand = l.ByHand && r.Model.Method == method
	l.Uplift = make([]float64, p.Horizon)
	for i, m := range p.Months() {
		l.Uplift[i] = l.Base[i] * b.uplift(key{x.ID, region}, m) / 100
	}
	return l, true
}

// count writes the lines of a draft again. Methods chosen by hand and
// overrides stay.
func (s *Service) count(tx *store.Tx, p *Plan) (int, error) {
	b := s.book(tx)
	old := map[key]Line{}
	for _, l := range s.lines.List(tx, func(l Line) bool { return l.PlanID == p.ID }) {
		old[key{l.ProductID, l.RegionID}] = l
	}
	n := 0
	regions := s.regions.List(tx, func(r Region) bool { return r.Active })
	for _, x := range s.products.List(tx, func(x Product) bool { return x.Active }) {
		for _, r := range regions {
			was, known := old[key{x.ID, r.ID}]
			method := ""
			if was.ByHand {
				method = was.Model.Method
			}
			l, ok := b.lineFor(*p, x, r.ID, method)
			if !ok {
				continue
			}
			n++
			save := s.lines.Insert
			if known {
				l.Meta, save = was.Meta, s.lines.Update
				delete(old, key{x.ID, r.ID})
			}
			if err := save(tx, &l); err != nil {
				return n, err
			}
		}
	}
	for _, l := range old { // the product or region is no longer in use
		if err := s.dropLine(tx, l.ID); err != nil {
			return n, err
		}
	}
	p.CountedAt = time.Now().UTC()
	return n, nil
}

func (s *Service) dropLine(tx *store.Tx, id int64) error {
	for _, o := range s.overrides.List(tx, func(o Override) bool { return o.LineID == id }) {
		if err := s.overrides.Delete(tx, o.ID); err != nil {
			return err
		}
	}
	return s.lines.Delete(tx, id)
}

// CreatePlan calculates a forecast from the sales up to the base month.
func (s *Service) CreatePlan(actor string, base Month, horizon int, note string) (int64, error) {
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		if err := checkMonth(base); err != nil {
			return fault.Invalid("base", "%s is not over yet. A plan starts from complete months.", base.Text())
		}
		if d, open := s.plans.First(tx, Plan.Draft); open {
			return fault.Invalid("", "Release or delete the draft on the basis of %s first.", d.Base.Text())
		}
		if s.sales.Count(tx, func(x Sale) bool { return x.Month == base }) == 0 {
			return fault.Invalid("base", "There are no sales for %s yet. Import them first.", base.Text())
		}
		set := s.current(tx)
		if horizon < set.Lag {
			return fault.Invalid("horizon", "The horizon must reach the lead time of %d months.", set.Lag)
		}
		p := Plan{Rules: set.Rules, Base: base, Horizon: horizon, Status: PlanDraft, Note: note}
		if err := s.plans.Insert(tx, &p); err != nil {
			return err
		}
		n, err := s.count(tx, &p)
		if err != nil {
			return err
		}
		if n == 0 {
			return fault.Invalid("base", "No product in use has sales in a region in use up to %s.", base.Text())
		}
		if err := s.plans.Update(tx, &p); err != nil {
			return err
		}
		id = p.ID
		return s.log.Add(tx, actor, "calculated", "plan", id, fmt.Sprintf("%s, %d months, %d forecasts", base, horizon, n))
	})
	return id, err
}

func (s *Service) draft(tx *store.Tx, id int64) (Plan, error) {
	p, err := s.plans.Get(tx, id)
	if err == nil && !p.Draft() {
		err = fault.Invalid("", "This plan is released and cannot be changed. Calculate a new one.")
	}
	return p, err
}

// Recalculate brings a draft up to date after sales, events or products
// changed.
func (s *Service) Recalculate(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		p.Rules = s.current(tx).Rules
		if p.Horizon < p.Lag {
			return fault.Invalid("", "The lead time in the rules is longer than the horizon of this plan.")
		}
		n, err := s.count(tx, &p)
		if err != nil {
			return err
		}
		if err := s.plans.Update(tx, &p); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "calculated again", "plan", id, fmt.Sprintf("%d forecasts", n))
	})
}

// Release freezes a draft. From then on it is the plan that others use and
// whose accuracy is measured.
func (s *Service) Release(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		if x, newer := s.plans.First(tx, func(x Plan) bool { return !x.Draft() && x.Base > p.Base }); newer {
			return fault.Invalid("", "A plan on the basis of %s is already released. An older one cannot follow it.", x.Base.Text())
		}
		p.Status, p.ReleasedAt, p.ReleasedBy = PlanReleased, time.Now().UTC(), actor
		if err := s.plans.Update(tx, &p); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "released", "plan", id, string(p.Base))
	})
}

// DeletePlan removes a draft.
func (s *Service) DeletePlan(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		for _, l := range s.lines.List(tx, func(l Line) bool { return l.PlanID == id }) {
			if err := s.dropLine(tx, l.ID); err != nil {
				return err
			}
		}
		if err := s.plans.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "deleted", "plan", id, string(p.Base))
	})
}

func (s *Service) draftLine(tx *store.Tx, planID, lineID int64) (Plan, Line, error) {
	p, err := s.draft(tx, planID)
	if err != nil {
		return p, Line{}, err
	}
	l, err := s.lines.Get(tx, lineID)
	if err == nil && l.PlanID != planID {
		err = store.ErrNotFound
	}
	return p, l, err
}

// SetMethod chooses the method of one forecast by hand; "" lets the test
// decide again.
func (s *Service) SetMethod(actor string, planID, lineID int64, method string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, l, err := s.draftLine(tx, planID, lineID)
		if err != nil {
			return err
		}
		x, err := s.products.Get(tx, l.ProductID)
		if err != nil {
			return err
		}
		n, ok := s.book(tx).lineFor(p, x, l.RegionID, method)
		if !ok {
			return fault.Invalid("", "There is no history for this forecast any more. Calculate the plan again.")
		}
		if method != "" && n.Model.Method != method {
			return fault.Invalid("method", "“%s” does not work with this history of %d months.", MethodName(method), n.Span)
		}
		n.Meta = l.Meta
		if err := s.lines.Update(tx, &n); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "method chosen", "forecast", lineID, n.Model.Text())
	})
}

// SetOverride replaces the forecast of a month by the number of a person.
func (s *Service) SetOverride(actor string, planID, lineID int64, m Month, qty float64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, l, err := s.draftLine(tx, planID, lineID)
		if err != nil {
			return err
		}
		i := m.Since(p.Base) - 1
		if i < 0 || i >= p.Horizon {
			return fault.Invalid("month", "%s is not in this plan.", m.Text())
		}
		o, found := s.overrides.First(tx, func(o Override) bool { return o.LineID == lineID && o.Month == m })
		o.PlanID, o.LineID, o.Month, o.Qty, o.Reason, o.By = planID, lineID, m, qty, reason, actor
		save := s.overrides.Insert
		if found {
			save = s.overrides.Update
		}
		if err := save(tx, &o); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "overridden", "forecast", lineID, fmt.Sprintf("%s: %g instead of %.2f, %s", m, qty, l.Statistic(i), reason))
	})
}

// RemoveOverride goes back to the calculated forecast.
func (s *Service) RemoveOverride(actor string, planID, lineID, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, _, err := s.draftLine(tx, planID, lineID); err != nil {
			return err
		}
		o, err := s.overrides.Get(tx, id)
		if err != nil {
			return err
		}
		if o.LineID != lineID {
			return store.ErrNotFound
		}
		if err := s.overrides.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "override removed", "forecast", lineID, string(o.Month))
	})
}

// Plans lists plans, newest first.
func (s *Service) Plans() ([]Plan, error) {
	var out []Plan
	err := s.db.View(func(tx *store.Tx) error {
		out = s.plans.List(tx, nil)
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Base != out[b].Base {
			return out[a].Base > out[b].Base
		}
		return out[a].ID > out[b].ID
	})
	return out, err
}

// inUse returns the released plan with the newest base month.
func (s *Service) inUse(tx *store.Tx) (Plan, bool) {
	var best Plan
	for _, p := range s.plans.List(tx, func(p Plan) bool { return !p.Draft() }) {
		if best.ID == 0 || p.Base >= best.Base {
			best = p
		}
	}
	return best, best.ID != 0
}

// LineRow is a forecast with everything a list shows.
type LineRow struct {
	Line
	Product   Product
	Region    Region
	Overrides map[Month]Override
	Final     []float64
	Sum       float64
	Before    float64 // sales of as many months before the forecast
	Limit     float64
}

// Tested reports whether a test was possible.
func (r LineRow) Tested() bool { return r.Best.Months > 0 }

// Problem says why somebody should look at the forecast; "" = fine.
func (r LineRow) Problem() string {
	switch {
	case r.Quiet >= 6:
		return "No sales for 6 months or more"
	case !r.Tested():
		return "History too short to test"
	case r.Best.WAPE > r.Limit:
		return "Large errors in the test"
	case r.Gaps > 0:
		return "Months without data"
	}
	return ""
}

// Growth compares the forecast with the sales of the same number of months
// before it, in percent.
func (r LineRow) Growth() float64 { return share(r.Sum-r.Before, r.Before) * 100 }

// Filter narrows the lines of a plan.
type Filter struct {
	Q, Family string
	RegionID  int64
	Problems  bool
}

// lineRows builds the rows of a plan.
func (s *Service) lineRows(tx *store.Tx, p Plan, b book, f Filter) ([]LineRow, error) {
	limit := s.current(tx).Limit
	over := map[int64]map[Month]Override{}
	for _, o := range s.overrides.List(tx, func(o Override) bool { return o.PlanID == p.ID }) {
		if over[o.LineID] == nil {
			over[o.LineID] = map[Month]Override{}
		}
		over[o.LineID][o.Month] = o
	}
	var out []LineRow
	for _, l := range s.lines.List(tx, func(l Line) bool { return l.PlanID == p.ID && (f.RegionID == 0 || l.RegionID == f.RegionID) }) {
		r := LineRow{Line: l, Overrides: over[l.ID], Limit: limit}
		var err error
		if r.Product, r.Region, err = s.seriesEnds(tx, key{l.ProductID, l.RegionID}); err != nil {
			return nil, err
		}
		if !has(r.Product.Label(), f.Q) || f.Family != "" && r.Product.Family != f.Family || f.Problems && r.Problem() == "" {
			continue
		}
		for i, m := range p.Months() {
			v := l.Statistic(i)
			if o, ok := r.Overrides[m]; ok {
				v = o.Qty
			}
			r.Final = append(r.Final, v)
			r.Sum += v
			r.Before += b.sales[key{l.ProductID, l.RegionID}][p.Base.Add(-i)].Qty
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Product.Code != out[b].Product.Code {
			return out[a].Product.Code < out[b].Product.Code
		}
		return out[a].Region.Code < out[b].Region.Code
	})
	return out, nil
}

// Total is one month of all lines in money.
type Total struct {
	Month  Month
	Value  float64
	Before float64 // sales one year earlier
	Sold   float64 // sales of the month itself, when they are known
	Known  bool
}

// Growth is the change against the year before in percent.
func (t Total) Growth() float64 { return share(t.Value-t.Before, t.Before) * 100 }

// PlanView is everything on the page of a plan.
type PlanView struct {
	Plan
	Rows    []LineRow
	Totals  []Total
	Sum     Total
	InUse   bool
	Stale   bool // sales, events or products changed after the calculation
	History []audit.Entry
}

func (s *Service) totals(p Plan, rows []LineRow, b book) ([]Total, Total) {
	var sum Total
	var out []Total
	for i, m := range p.Months() {
		t := Total{Month: m, Known: m <= b.last}
		for _, r := range rows {
			k := key{r.ProductID, r.RegionID}
			t.Value += r.Final[i] * r.Product.Price
			t.Before += b.sales[k][m.Add(-12)].Qty * r.Product.Price
			t.Sold += b.sales[k][m].Qty * r.Product.Price
		}
		sum.Value, sum.Before, sum.Sold = sum.Value+t.Value, sum.Before+t.Before, sum.Sold+t.Sold
		out = append(out, t)
	}
	return out, sum
}

// PlanByID returns a plan with the lines that match a filter.
func (s *Service) PlanByID(id int64, f Filter) (PlanView, error) {
	var v PlanView
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v.Plan, err = s.plans.Get(tx, id); err != nil {
			return err
		}
		b := s.book(tx)
		if v.Rows, err = s.lineRows(tx, v.Plan, b, f); err != nil {
			return err
		}
		v.Totals, v.Sum = s.totals(v.Plan, v.Rows, b)
		used, _ := s.inUse(tx)
		v.InUse = used.ID == id
		late := func(m store.Meta) bool { return m.UpdatedAt.After(v.CountedAt) }
		if v.Draft() {
			v.Stale = s.sales.Count(tx, func(x Sale) bool { return x.Month <= v.Base && late(x.Meta) })+
				s.products.Count(tx, func(x Product) bool { return late(x.Meta) }) > 0
			for _, e := range s.log.All(tx) { // also finds deleted events
				if !late(e.Meta) {
					break
				}
				v.Stale = v.Stale || e.Entity == "event"
			}
		}
		v.History = s.log.For(tx, "plan", id)
		return nil
	})
	return v, err
}

// CurrentPlan returns the plan in use; ID 0 when none is released.
func (s *Service) CurrentPlan(f Filter) (PlanView, error) {
	var id int64
	err := s.db.View(func(tx *store.Tx) error {
		p, _ := s.inUse(tx)
		id = p.ID
		return nil
	})
	if err != nil || id == 0 {
		return PlanView{}, err
	}
	return s.PlanByID(id, f)
}

// Cell is one month of a forecast.
type Cell struct {
	Month    Month
	Base     float64
	Uplift   float64
	Override *Override
	Final    float64
	Low      float64 // range that holds the sales in about 8 of 10 cases
	High     float64
	Before   float64 // sales one year earlier
	Sold     float64
	Known    bool
}

// LineView is everything on the page of one forecast.
type LineView struct {
	LineRow
	Plan    Plan
	Points  []Point
	Cells   []Cell
	History []audit.Entry
}

// z80 is the factor of a normal distribution for a range of 80 %.
const z80 = 1.2816

// LineByID returns one forecast with its history.
func (s *Service) LineByID(planID, lineID int64) (LineView, error) {
	var v LineView
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v.Plan, err = s.plans.Get(tx, planID); err != nil {
			return err
		}
		l, err := s.lines.Get(tx, lineID)
		if err != nil || l.PlanID != planID {
			return store.ErrNotFound
		}
		b := s.book(tx)
		rows, err := s.lineRows(tx, v.Plan, b, Filter{RegionID: l.RegionID})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.ID == lineID {
				v.LineRow = r
			}
		}
		k := key{l.ProductID, l.RegionID}
		v.Points = b.series(v.Product, l.RegionID, v.Plan.Base)
		for i, m := range v.Plan.Months() {
			c := Cell{Month: m, Base: l.Base[i], Uplift: l.Uplift[i], Final: v.Final[i], Before: b.sales[k][m.Add(-12)].Qty}
			if x, ok := b.sales[k][m]; ok {
				c.Sold, c.Known = x.Qty, true
			}
			if o, ok := v.Overrides[m]; ok {
				c.Override = &o
			}
			c.Low, c.High = c.Final-z80*l.Best.RMSE, c.Final+z80*l.Best.RMSE
			c.Low = max(0, c.Low)
			v.Cells = append(v.Cells, c)
		}
		v.History = s.log.For(tx, "forecast", lineID)
		return nil
	})
	return v, err
}

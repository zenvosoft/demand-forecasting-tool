package domain

import (
	"sort"

	"zenvosoft.com/demand-forecasting-tool/internal/platform/store"
)

// How the accuracy report is grouped.
const (
	ByProduct = "product"
	ByFamily  = "family"
	ByRegion  = "region"
	ByMonth   = "month"
)

// Accuracy compares three forecasts with the sales of a group: the released
// one, the calculated one without overrides, and the last known month.
type Accuracy struct {
	Name     string
	Final    Errors
	Computed Errors
	Naive    Errors
}

// Gain is what the released forecast is better than the naive one, in points
// of WAPE. Below 0 the work has made it worse.
func (a Accuracy) Gain() float64 { return a.Naive.WAPE() - a.Final.WAPE() }

// ByHand is what the overrides brought, in points of WAPE.
func (a Accuracy) ByHand() float64 { return a.Computed.WAPE() - a.Final.WAPE() }

func (a *Accuracy) add(final, computed, naive, sold, price float64) {
	a.Final.add(final, sold, price)
	a.Computed.add(computed, sold, price)
	a.Naive.add(naive, sold, price)
}

// AccuracyReport is the comparison for a period.
type AccuracyReport struct {
	Rows      []Accuracy
	Total     Accuracy
	Lag       int
	Hindsight bool // some of the plans were calculated after the fact
}

// AccuracyBetween measures released plans against the sales of the months from
// and to. lag is the number of months between the base month of a plan and the
// month that is measured. If two plans have the same base, the last one counts.
// Quantities are weighted with the price, so that products can be added up.
func (s *Service) AccuracyBetween(by string, lag int, from, to Month) (AccuracyReport, error) {
	var out AccuracyReport
	err := s.db.View(func(tx *store.Tx) error {
		if lag < 1 {
			lag = s.current(tx).Lag
		}
		out = s.accuracy(tx, by, lag, from, to)
		return nil
	})
	return out, err
}

func (s *Service) accuracy(tx *store.Tx, by string, lag int, from, to Month) AccuracyReport {
	out := AccuracyReport{Lag: lag, Total: Accuracy{Name: "All"}}
	b := s.book(tx)
	plans := map[Month]Plan{}
	for _, p := range s.plans.List(tx, func(p Plan) bool { return !p.Draft() && p.Horizon >= lag }) {
		if m := p.Base.Add(lag); m >= from && m <= to && m <= b.last {
			plans[p.Base] = p
		}
	}
	groups := map[string]*Accuracy{}
	for _, p := range plans {
		out.Hindsight = out.Hindsight || p.Hindsight()
		m := p.Base.Add(lag)
		rows, err := s.lineRows(tx, p, b, Filter{})
		if err != nil {
			continue
		}
		for _, r := range rows {
			sold := b.sales[key{r.ProductID, r.RegionID}][m].Qty
			name := r.Product.Label()
			switch by {
			case ByFamily:
				if name = r.Product.Family; name == "" {
					name = "No family"
				}
			case ByRegion:
				name = r.Region.Name
			case ByMonth:
				name = string(m)
			}
			g := groups[name]
			if g == nil {
				g = &Accuracy{Name: name}
				groups[name] = g
			}
			for _, a := range []*Accuracy{g, &out.Total} {
				a.add(r.Final[lag-1], r.Statistic(lag-1), r.Last, sold, r.Product.Price)
			}
		}
	}
	for _, g := range groups {
		out.Rows = append(out.Rows, *g)
	}
	sort.Slice(out.Rows, func(a, b int) bool {
		x, y := out.Rows[a], out.Rows[b]
		if by != ByMonth && x.Final.abs != y.Final.abs {
			return x.Final.abs > y.Final.abs // the group that costs most accuracy first
		}
		return x.Name < y.Name
	})
	return out
}

// Overview is the data of the dashboard.
type Overview struct {
	Last     Month // newest sales month
	Behind   int   // complete months without sales
	Products int
	Regions  int
	Plan     PlanView // in use
	Draft    Plan
	Problems []LineRow
	Accuracy AccuracyReport // last six months
}

// Overview collects the dashboard.
func (s *Service) Overview() (Overview, error) {
	var o Overview
	var inUse int64
	err := s.db.View(func(tx *store.Tx) error {
		b := s.book(tx)
		o.Last = b.last
		if o.Last != "" {
			o.Behind = max(0, ThisMonth().Since(o.Last)-1)
			o.Accuracy = s.accuracy(tx, ByFamily, s.current(tx).Lag, o.Last.Add(-5), o.Last)
		}
		o.Products = s.products.Count(tx, func(p Product) bool { return p.Active })
		o.Regions = s.regions.Count(tx, func(r Region) bool { return r.Active })
		o.Draft, _ = s.plans.First(tx, Plan.Draft)
		p, _ := s.inUse(tx)
		inUse = p.ID
		return nil
	})
	if err != nil || inUse == 0 {
		return o, err
	}
	if o.Plan, err = s.PlanByID(inUse, Filter{}); err != nil {
		return o, err
	}
	for _, r := range o.Plan.Rows {
		if r.Problem() != "" {
			o.Problems = append(o.Problems, r)
		}
	}
	sort.SliceStable(o.Problems, func(a, b int) bool {
		x, y := o.Problems[a], o.Problems[b]
		return x.Best.MAE*x.Product.Price > y.Best.MAE*y.Product.Price
	})
	o.Problems = o.Problems[:min(10, len(o.Problems))]
	return o, nil
}

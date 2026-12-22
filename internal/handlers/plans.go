package handlers

import (
	"fmt"
	"html/template"
	"strconv"
	"time"

	"zenvosoft.com/demand-forecasting-tool/internal/domain"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/web"
)

func (s *server) planList(c *web.Ctx) error {
	list, err := s.svc.Plans()
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("plans", "Plans", struct {
		Rows  []domain.Plan
		Pager web.Pager
	}{rows, pager})
}

func (s *server) planNew(c *web.Ctx) error {
	set, err := s.svc.Settings()
	if err != nil {
		return err
	}
	g, err := s.svc.SalesGrid("", "", 0, "")
	if err != nil {
		return err
	}
	return c.Render("plan_new", "Calculate a plan", web.NewForm(map[string]string{"base": string(g.Last), "horizon": strconv.Itoa(set.Horizon)}))
}

func (s *server) planCreate(c *web.Ctx) error {
	f := c.Form()
	base, horizon, note := month(f, "base", "Last month of sales"), f.Int("horizon", "Months to forecast", 1, 24, true), f.Text("note", "Note", 300, false)
	if f.OK() {
		id, err := s.svc.CreatePlan(c.Actor(), base, int(horizon), note)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/plans/%d", id), "ok", "The plan is calculated. Look at the marked forecasts, then release it.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("plan_new", "Calculate a plan", f)
}

type planPage struct {
	domain.PlanView
	F        *web.Form
	Pager    web.Pager
	Families []web.Option
	Regions  []web.Option
	Chart    template.HTML
	Export   string
	Problems int
	Ahead    []domain.Month // first months, shown in the list
}

func planFilter(c *web.Ctx) domain.Filter {
	return domain.Filter{Q: c.Query("q"), Family: c.Query("family"), RegionID: queryID(c, "region"), Problems: c.Query("problems") == "on"}
}

func (s *server) planView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PlanByID(id, planFilter(c))
	if err != nil {
		return err
	}
	d := planPage{PlanView: v, Chart: totalChart(v.Totals), Export: exportLink(c, fmt.Sprintf("/plans/%d/export.csv", id))}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "family": c.Query("family"), "region": c.Query("region"), "problems": c.Query("problems")})
	for _, r := range v.Rows {
		if r.Problem() != "" {
			d.Problems++
		}
	}
	d.Ahead = v.Months()[:min(4, v.Horizon)]
	if d.Families, err = s.familyOptions(); err != nil {
		return err
	}
	if d.Regions, err = s.regionOptions(false); err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, v.Rows, 25)
	return c.Render("plan", "Plan from "+v.Base.Text(), d)
}

func (s *server) planExport(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PlanByID(id, planFilter(c))
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range v.Rows {
		for i, m := range v.Months() {
			reason := r.Overrides[m].Reason
			rows = append(rows, []string{r.Product.Code, r.Product.Name, r.Product.Family, r.Region.Code, string(m), r.Product.Unit,
				fixed(r.Final[i], 2), fixed(r.Base[i], 2), fixed(r.Uplift[i], 2), reason, fixed(r.Final[i]*r.Product.Price, 2), r.Model.Text(), fixed(r.Best.WAPE, 1)})
		}
	}
	return c.CSV(fmt.Sprintf("forecast-%s.csv", v.Base), []string{"product", "name", "family", "region", "month", "unit", "forecast", "calculated", "events", "override_reason", "value", "method", "test_wape_pct"}, rows)
}

type linePage struct {
	domain.LineView
	Chart   template.HTML
	F       *web.Form
	Methods []web.Option
	Months  []web.Option
	Path    string
}

func lineID(c *web.Ctx) (plan, line int64, err error) {
	if plan, err = c.PathID(); err != nil {
		return 0, 0, err
	}
	line, err = pathID(c, "line")
	return plan, line, err
}

func (s *server) lineView(c *web.Ctx) error {
	plan, line, err := lineID(c)
	if err != nil {
		return err
	}
	v, err := s.svc.LineByID(plan, line)
	if err != nil {
		return err
	}
	d := linePage{LineView: v, Chart: lineChart(v), F: web.NewForm(nil), Path: fmt.Sprintf("/plans/%d/lines/%d", plan, line)}
	if v.ByHand {
		d.F.Values.Set("method", v.Model.Method)
	}
	for _, m := range domain.Methods {
		d.Methods = append(d.Methods, web.Option{Value: m, Label: domain.MethodName(m)})
	}
	for _, m := range v.Plan.Months() {
		d.Months = append(d.Months, web.Option{Value: string(m), Label: m.Text()})
	}
	return c.Render("line", v.Product.Label()+", "+v.Region.Name, d)
}

func lineAct(c *web.Ctx, done string, do func(plan, line int64, f *web.Form) error) error {
	plan, line, err := lineID(c)
	if err != nil {
		return err
	}
	if err := do(plan, line, c.Form()); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/plans/%d/lines/%d", plan, line), "ok", done)
}

func (s *server) lineMethod(c *web.Ctx) error {
	return lineAct(c, "The forecast was calculated with this choice.", func(plan, line int64, f *web.Form) error {
		var choices []web.Option
		for _, m := range domain.Methods {
			choices = append(choices, web.Option{Value: m})
		}
		m := f.Choice("method", "Method", choices, false)
		if err := formFault(f); err != nil {
			return err
		}
		return s.svc.SetMethod(c.Actor(), plan, line, m)
	})
}

func (s *server) lineOverride(c *web.Ctx) error {
	return lineAct(c, "The forecast of this month was changed by hand.", func(plan, line int64, f *web.Form) error {
		m, qty, reason := month(f, "month", "Month"), f.Float("qty", "Quantity", 0, maxQty, true), f.Text("reason", "Reason", 200, true)
		if err := formFault(f); err != nil {
			return err
		}
		return s.svc.SetOverride(c.Actor(), plan, line, m, qty, reason)
	})
}

func (s *server) lineRestore(c *web.Ctx) error {
	return lineAct(c, "Back to the calculated forecast.", func(plan, line int64, _ *web.Form) error {
		id, err := pathID(c, "override")
		if err != nil {
			return err
		}
		return s.svc.RemoveOverride(c.Actor(), plan, line, id)
	})
}

// Accuracy.

var accuracyGroups = []web.Option{
	{Value: domain.ByProduct, Label: "Product"},
	{Value: domain.ByFamily, Label: "Family"},
	{Value: domain.ByRegion, Label: "Region"},
	{Value: domain.ByMonth, Label: "Month"},
}

type accuracyPage struct {
	domain.AccuracyReport
	F      *web.Form
	By     string
	Groups []web.Option
	Export string
	Pager  web.Pager
}

func (s *server) accuracyData(c *web.Ctx) (accuracyPage, error) {
	d := accuracyPage{Groups: accuracyGroups, By: accuracyGroups[0].Label, Export: exportLink(c, "/accuracy/export.csv")}
	by := accuracyGroups[0].Value
	for _, g := range accuracyGroups {
		if g.Value == c.Query("by") {
			by, d.By = g.Value, g.Label
		}
	}
	to := queryMonth(c, "to")
	if to == "" {
		to = domain.ThisMonth().Add(-1)
	}
	from := queryMonth(c, "from")
	if from == "" || from > to {
		from = to.Add(-11)
	}
	lag, _ := strconv.Atoi(c.Query("lag"))
	var err error
	d.AccuracyReport, err = s.svc.AccuracyBetween(by, min(lag, 24), from, to)
	d.F = web.NewForm(map[string]string{"by": by, "from": string(from), "to": string(to), "lag": strconv.Itoa(d.Lag)})
	return d, err
}

func (s *server) accuracy(c *web.Ctx) error {
	d, err := s.accuracyData(c)
	if err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, d.Rows, 25)
	return c.Render("accuracy", "Accuracy", d)
}

func (s *server) accuracyExport(c *web.Ctx) error {
	d, err := s.accuracyData(c)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range d.Rows {
		rows = append(rows, []string{r.Name, whole(r.Final.N), fixed(r.Final.Sales(), 2), fixed(r.Final.Forecast(), 2), percent(r, r.Final.WAPE()), percent(r, r.Final.Bias()), percent(r, r.Computed.WAPE()), percent(r, r.Naive.WAPE()), percent(r, r.Gain())})
	}
	return c.CSV("accuracy.csv", []string{c.R.URL.Query().Get("by"), "forecasts", "sales_value", "forecast_value", "wape_pct", "bias_pct", "wape_calculated_pct", "wape_last_month_pct", "gain_points"}, rows)
}

// percent is empty when nothing was sold: a share of nothing does not exist.
func percent(a domain.Accuracy, v float64) string {
	if a.Final.Sales() == 0 {
		return ""
	}
	return fixed(v, 1)
}

// JSON API.

type apiCell struct {
	Product  string       `json:"product"`
	Region   string       `json:"region"`
	Month    domain.Month `json:"month"`
	Unit     string       `json:"unit"`
	Forecast float64      `json:"forecast"`
	ByHand   bool         `json:"by_hand"`
}

// apiForecast returns the released plan with the newest base month. Filters:
// q (product), family and month.
func (s *server) apiForecast(c *web.Ctx) error {
	v, err := s.svc.CurrentPlan(domain.Filter{Q: c.Query("q"), Family: c.Query("family")})
	if err != nil {
		return err
	}
	if v.ID == 0 {
		return c.JSON(404, map[string]string{"error": "No plan is released yet."})
	}
	only := queryMonth(c, "month")
	out := []apiCell{}
	for _, r := range v.Rows {
		for i, m := range v.Months() {
			if only != "" && m != only {
				continue
			}
			_, hand := r.Overrides[m]
			out = append(out, apiCell{Product: r.Product.Code, Region: r.Region.Code, Month: m, Unit: r.Product.Unit, Forecast: r.Final[i], ByHand: hand})
		}
	}
	return c.JSON(200, map[string]any{"plan": v.ID, "base": v.Base, "released_at": v.ReleasedAt.UTC().Format(time.RFC3339), "forecast": out})
}

// apiAccuracy returns the accuracy report. Filters as on the page: by, lag,
// from and to.
func (s *server) apiAccuracy(c *web.Ctx) error {
	d, err := s.accuracyData(c)
	if err != nil {
		return err
	}
	type row struct {
		Name  string  `json:"name"`
		N     int     `json:"forecasts"`
		Sales float64 `json:"sales_value"`
		WAPE  float64 `json:"wape_pct"`
		Bias  float64 `json:"bias_pct"`
		Naive float64 `json:"wape_last_month_pct"`
	}
	conv := func(a domain.Accuracy) row {
		return row{a.Name, a.Final.N, a.Final.Sales(), a.Final.WAPE(), a.Final.Bias(), a.Naive.WAPE()}
	}
	rows := []row{}
	for _, r := range d.Rows {
		rows = append(rows, conv(r))
	}
	return c.JSON(200, map[string]any{"lag": d.Lag, "rows": rows, "total": conv(d.Total)})
}

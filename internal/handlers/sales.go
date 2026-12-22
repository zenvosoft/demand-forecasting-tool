package handlers

import (
	"fmt"
	"html/template"
	"math"
	"strconv"

	"zenvosoft.com/demand-forecasting-tool/internal/domain"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/fault"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/web"
)

type salesPage struct {
	domain.Grid
	F        *web.Form
	Pager    web.Pager
	Families []web.Option
	Regions  []web.Option
	Before   domain.Month
	To       domain.Month
}

func (s *server) salesGrid(c *web.Ctx) error {
	g, err := s.svc.SalesGrid(c.Query("q"), c.Query("family"), queryID(c, "region"), queryMonth(c, "to"))
	if err != nil {
		return err
	}
	d := salesPage{Grid: g, F: web.NewForm(map[string]string{"q": c.Query("q"), "family": c.Query("family"), "region": c.Query("region"), "to": string(queryMonth(c, "to"))})}
	if d.Families, err = s.familyOptions(); err != nil {
		return err
	}
	if d.Regions, err = s.regionOptions(false); err != nil {
		return err
	}
	if len(g.Months) > 0 {
		d.To = g.Months[len(g.Months)-1]
		d.F.Values.Set("to", string(d.To))
	}
	d.Rows, d.Pager = web.Paginate(c, g.Rows, 25)
	return c.Render("sales", "Sales history", d)
}

func (s *server) salesExport(c *web.Ctx) error {
	list, err := s.svc.AllSales()
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, x := range list {
		clean := ""
		if x.Corrected {
			clean = web.FormatFloat(x.Clean)
		}
		rows = append(rows, []string{x.Product, x.Region, string(x.Month), web.FormatFloat(x.Qty), clean, x.Reason})
	}
	return c.CSV("sales.csv", []string{"product", "region", "month", "quantity", "corrected_to", "reason"}, rows)
}

var saleColumns = []string{"product", "region", "month", "quantity"}

func salesImportPage(f *web.Form) importPage {
	return importPage{F: f, Title: "Import sales", Action: "/sales/import", Back: "/sales", Columns: "product,region,month,quantity", Notes: []string{
		"One line per product, region and month. product and region are the codes.",
		"month is 2026-03, or any date in that month such as 2026-03-31. Only months that are over can be loaded.",
		"quantity in the unit of the product, with a decimal point, not below 0. Net returns against the month in which the goods were sold.",
		"A month that is already there gets the new quantity. A correction of that month is dropped when the quantity changes.",
		"Months without a line count as 0 in the forecast, so load a 0 or leave the line out, but do not leave out months that you simply do not have.",
	}}
}

func (s *server) salesImport(c *web.Ctx) error {
	return c.Render("import", "Import sales", salesImportPage(web.NewForm(nil)))
}

func (s *server) salesImportSave(c *web.Ctx) error {
	f := c.Form()
	sum, err := s.importSales(c)
	if err == nil {
		text := fmt.Sprintf("%d months added, %d changed, %d were the same.", sum.Added, sum.Changed, sum.Same)
		if sum.Dropped > 0 {
			text += fmt.Sprintf(" Corrections dropped because the quantity changed: %d.", sum.Dropped)
		}
		return c.Redirect("/sales", "ok", text)
	}
	if !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("import", "Import sales", salesImportPage(f))
}

func (s *server) importSales(c *web.Ctx) (domain.Loaded, error) {
	text, err := importText(c)
	if err != nil {
		return domain.Loaded{}, err
	}
	t, err := readTable(text, saleColumns, saleColumns)
	if err != nil {
		return domain.Loaded{}, err
	}
	list := make([]domain.SaleInput, 0, len(t.rows))
	for i := range t.rows {
		f := t.form(i)
		x := domain.SaleInput{Product: f.Text("product", "product", 40, true), Region: f.Text("region", "region", 20, true), Month: month(f, "month", "month"), Qty: f.Float("quantity", "quantity", 0, maxQty, true)}
		if err := t.fault(i, f); err != nil {
			return domain.Loaded{}, err
		}
		list = append(list, x)
	}
	return s.svc.ImportSales(c.Actor(), list)
}

type seriesPage struct {
	domain.Series
	Chart template.HTML
	Rows  []domain.Point // newest first
	Pager web.Pager
	Path  string
}

func (s *server) seriesView(c *web.Ctx) error {
	p, r, err := seriesID(c)
	if err != nil {
		return err
	}
	x, err := s.svc.SeriesOf(p, r)
	if err != nil {
		return err
	}
	d := seriesPage{Series: x, Chart: historyChart("Sales of "+x.Product.Label()+", "+x.Region.Name, x.Points), Path: fmt.Sprintf("/series/%d/%d", p, r)}
	var rows []domain.Point
	for i := len(x.Points) - 1; i >= 0; i-- {
		rows = append(rows, x.Points[i])
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 24)
	return c.Render("series", x.Product.Label()+", "+x.Region.Name, d)
}

func seriesID(c *web.Ctx) (product, region int64, err error) {
	if product, err = pathID(c, "product"); err != nil {
		return 0, 0, err
	}
	region, err = pathID(c, "region")
	return product, region, err
}

// seriesAct runs a small form on the page of a series.
func seriesAct(c *web.Ctx, done string, do func(product, region int64, f *web.Form) error) error {
	p, r, err := seriesID(c)
	if err != nil {
		return err
	}
	if err := do(p, r, c.Form()); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/series/%d/%d", p, r), "ok", done)
}

func (s *server) saleSet(c *web.Ctx) error {
	return seriesAct(c, "Sales saved.", func(p, r int64, f *web.Form) error {
		m, qty := month(f, "month", "Month"), f.Float("qty", "Quantity", 0, maxQty, true)
		if err := formFault(f); err != nil {
			return err
		}
		return s.svc.SetSale(c.Actor(), p, r, m, qty)
	})
}

func (s *server) saleCorrect(c *web.Ctx) error {
	return seriesAct(c, "The forecast uses the corrected quantity from now on.", func(p, r int64, f *web.Form) error {
		m, qty, reason := month(f, "month", "Month"), f.Float("clean", "Normal quantity", 0, maxQty, true), f.Text("reason", "Reason", 200, true)
		if err := formFault(f); err != nil {
			return err
		}
		return s.svc.Correct(c.Actor(), p, r, m, qty, reason, false)
	})
}

func (s *server) saleRestore(c *web.Ctx) error {
	return seriesAct(c, "The correction was removed.", func(p, r int64, f *web.Form) error {
		m := month(f, "month", "Month")
		if err := formFault(f); err != nil {
			return err
		}
		return s.svc.Correct(c.Actor(), p, r, m, 0, "", true)
	})
}

// Events.

func (s *server) eventList(c *web.Ctx) error {
	list, err := s.svc.Events()
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("events", "Events", struct {
		Rows  []domain.EventRow
		Pager web.Pager
	}{rows, pager})
}

func (s *server) eventForm(f *web.Form, id int64) (formPage, error) {
	d := editPage(f, id, "/events", "event")
	var err error
	if d.Products, err = s.productOptions(true, 0); err != nil {
		return d, err
	}
	d.Regions, err = s.regionOptions(true)
	return d, err
}

func (s *server) eventNew(c *web.Ctx) error {
	d, err := s.eventForm(web.NewForm(map[string]string{"product_id": c.Query("product"), "region_id": c.Query("region")}), 0)
	if err != nil {
		return err
	}
	return c.Render("event_form", d.Title, d)
}

func (s *server) eventEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	e, err := s.svc.EventByID(id)
	if err != nil {
		return err
	}
	d, err := s.eventForm(web.NewForm(map[string]string{"name": e.Name, "product_id": web.IDString(e.ProductID), "region_id": web.IDString(e.RegionID), "from": string(e.From), "to": string(e.To), "percent": web.FormatFloat(e.Percent)}), id)
	if err != nil {
		return err
	}
	return c.Render("event_form", d.Title, d)
}

func (s *server) eventCreate(c *web.Ctx) error { return s.eventSave(c, 0) }

func (s *server) eventUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.eventSave(c, id)
}

func (s *server) eventSave(c *web.Ctx, id int64) error {
	f := c.Form()
	e := domain.Event{Name: f.Text("name", "Name", 100, true), ProductID: f.ID("product_id", "Product", true), RegionID: f.ID("region_id", "Region", false),
		From: month(f, "from", "First month"), To: month(f, "to", "Last month"), Percent: f.Float("percent", "Change", -95, 1000, true)}
	e.ID = id
	if f.OK() {
		err := s.svc.SaveEvent(c.Actor(), e)
		if err == nil {
			return c.Redirect("/events", "ok", "Event saved. Calculate the draft plan again to take it in.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.eventForm(f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("event_form", d.Title, d)
}

// apiSales loads sales, for example from an ERP system at the end of a month.
func (s *server) apiSales(c *web.Ctx) error {
	var in struct {
		Sales []struct {
			Product  string   `json:"product"`
			Region   string   `json:"region"`
			Month    string   `json:"month"`
			Quantity *float64 `json:"quantity"`
		} `json:"sales"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len(in.Sales) == 0 || len(in.Sales) > maxRows {
		return fault.Invalid("sales", "Send between 1 and %d lines.", maxRows)
	}
	list := make([]domain.SaleInput, 0, len(in.Sales))
	for i, x := range in.Sales {
		m, ok := domain.ParseMonth(x.Month)
		if !ok {
			return fault.Invalid("sales", "Sales line %d: month must look like 2026-03.", i+1)
		}
		if x.Quantity == nil || *x.Quantity < 0 || *x.Quantity > maxQty || math.IsNaN(*x.Quantity) {
			return fault.Invalid("sales", "Sales line %d: quantity must be 0 or more.", i+1)
		}
		list = append(list, domain.SaleInput{Product: x.Product, Region: x.Region, Month: m, Qty: *x.Quantity})
	}
	sum, err := s.svc.ImportSales(c.Actor(), list)
	if err != nil {
		return err
	}
	return c.JSON(200, map[string]int{"added": sum.Added, "changed": sum.Changed, "same": sum.Same, "corrections_dropped": sum.Dropped})
}

func whole(n int) string { return strconv.Itoa(n) }

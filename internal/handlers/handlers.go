// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"fmt"
	"html/template"
	"strconv"

	"zenvosoft.com/demand-forecasting-tool/internal/domain"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/auth"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/web"
)

const (
	maxQty   = 1e12
	maxPrice = 1e9
)

type server struct {
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)

	app.Page("GET /sales", auth.Viewer, s.salesGrid)
	app.Page("GET /sales/export.csv", auth.Viewer, s.salesExport)
	app.Page("GET /sales/import", auth.Operator, s.salesImport)
	app.Page("POST /sales/import", auth.Operator, s.salesImportSave)
	app.Page("GET /series/{product}/{region}", auth.Viewer, s.seriesView)
	app.Page("POST /series/{product}/{region}/sales", auth.Operator, s.saleSet)
	app.Page("POST /series/{product}/{region}/correct", auth.Operator, s.saleCorrect)
	app.Page("POST /series/{product}/{region}/restore", auth.Operator, s.saleRestore)

	app.Page("GET /events", auth.Viewer, s.eventList)
	app.Page("GET /events/new", auth.Operator, s.eventNew)
	app.Page("POST /events/new", auth.Operator, s.eventCreate)
	app.Page("GET /events/{id}/edit", auth.Operator, s.eventEdit)
	app.Page("POST /events/{id}/edit", auth.Operator, s.eventUpdate)
	app.Page("POST /events/{id}/delete", auth.Operator, act("/events", "Event deleted.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return s.svc.DeleteEvent(c.Actor(), id)
	}))

	app.Page("GET /plans", auth.Viewer, s.planList)
	app.Page("GET /plans/new", auth.Supervisor, s.planNew)
	app.Page("POST /plans/new", auth.Supervisor, s.planCreate)
	app.Page("GET /plans/{id}", auth.Viewer, s.planView)
	app.Page("GET /plans/{id}/export.csv", auth.Viewer, s.planExport)
	app.Page("POST /plans/{id}/recalculate", auth.Operator, act("/plans/%d", "The plan was calculated again.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return s.svc.Recalculate(c.Actor(), id)
	}))
	app.Page("POST /plans/{id}/release", auth.Supervisor, act("/plans/%d", "The plan is released. Its accuracy will be measured.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return s.svc.Release(c.Actor(), id)
	}))
	app.Page("POST /plans/{id}/delete", auth.Supervisor, act("/plans", "The draft was deleted.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return s.svc.DeletePlan(c.Actor(), id)
	}))
	app.Page("GET /plans/{id}/lines/{line}", auth.Viewer, s.lineView)
	app.Page("POST /plans/{id}/lines/{line}/method", auth.Operator, s.lineMethod)
	app.Page("POST /plans/{id}/lines/{line}/override", auth.Operator, s.lineOverride)
	app.Page("POST /plans/{id}/lines/{line}/overrides/{override}/remove", auth.Operator, s.lineRestore)

	app.Page("GET /accuracy", auth.Viewer, s.accuracy)
	app.Page("GET /accuracy/export.csv", auth.Viewer, s.accuracyExport)

	app.Page("GET /products", auth.Viewer, s.productList)
	app.Page("GET /products/new", auth.Supervisor, s.productNew)
	app.Page("POST /products/new", auth.Supervisor, s.productCreate)
	app.Page("GET /products/import", auth.Supervisor, s.productImport)
	app.Page("POST /products/import", auth.Supervisor, s.productImportSave)
	app.Page("GET /products/{id}/edit", auth.Supervisor, s.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, s.productUpdate)
	app.Page("GET /regions", auth.Viewer, s.regionList)
	app.Page("GET /regions/new", auth.Supervisor, s.regionNew)
	app.Page("POST /regions/new", auth.Supervisor, s.regionCreate)
	app.Page("GET /regions/{id}/edit", auth.Supervisor, s.regionEdit)
	app.Page("POST /regions/{id}/edit", auth.Supervisor, s.regionUpdate)
	app.Page("GET /settings", auth.Viewer, s.settings)
	app.Page("POST /settings", auth.Supervisor, s.settingsSave)

	app.API("POST /api/v1/sales", auth.Operator, s.apiSales)
	app.API("GET /api/v1/forecast", auth.Viewer, s.apiForecast)
	app.API("GET /api/v1/accuracy", auth.Viewer, s.apiAccuracy)
}

type dashboardPage struct {
	domain.Overview
	Chart template.HTML
}

func (s *server) dashboard(c *web.Ctx) error {
	o, err := s.svc.Overview()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", dashboardPage{Overview: o, Chart: totalChart(o.Plan.Totals)})
}

func (s *server) regionOptions(activeOnly bool) ([]web.Option, error) {
	list, err := s.svc.Regions(activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, r := range list {
		out = append(out, web.Option{Value: web.IDString(r.ID), Label: r.Name})
	}
	return out, err
}

func (s *server) productOptions(activeOnly bool, except int64) ([]web.Option, error) {
	list, err := s.svc.Products("", "", activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, p := range list {
		if p.ID != except {
			out = append(out, web.Option{Value: web.IDString(p.ID), Label: p.Label()})
		}
	}
	return out, err
}

func (s *server) familyOptions() ([]web.Option, error) {
	list, err := s.svc.Families()
	return options(list), err
}

type formPage struct {
	F        *web.Form
	Title    string
	Action   string
	Back     string
	New      bool
	Products []web.Option
	Regions  []web.Option
}

func editPage(f *web.Form, id int64, base, noun string) formPage {
	if id == 0 {
		return formPage{F: f, Title: "Add " + noun, Action: base + "/new", Back: base, New: true}
	}
	return formPage{F: f, Title: "Edit " + noun, Action: fmt.Sprintf("%s/%d/edit", base, id), Back: base}
}

// Settings.

func (s *server) settings(c *web.Ctx) error {
	x, err := s.svc.Settings()
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"lag": strconv.Itoa(x.Lag), "tests": strconv.Itoa(x.Tests), "window": strconv.Itoa(x.Window), "horizon": strconv.Itoa(x.Horizon), "limit": web.FormatFloat(x.Limit)})
	return c.Render("settings", "Planning rules", f)
}

func (s *server) settingsSave(c *web.Ctx) error {
	f := c.Form()
	x := domain.Settings{
		Rules: domain.Rules{
			Lag:    int(f.Int("lag", "Lead time", 1, 12, true)),
			Tests:  int(f.Int("tests", "Test months", 3, 24, true)),
			Window: int(f.Int("window", "Months of the average", 2, 12, true)),
		},
		Horizon: int(f.Int("horizon", "Horizon", 1, 24, true)),
		Limit:   f.Float("limit", "Limit", 1, 1000, true),
	}
	if f.OK() {
		err := s.svc.SaveSettings(c.Actor(), x)
		if err == nil {
			return c.Redirect("/settings", "ok", "Rules saved. They count for new plans and when a draft is calculated again.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("settings", "Planning rules", f)
}

// Products.

type productListPage struct {
	F        *web.Form
	Rows     []domain.Product
	Pager    web.Pager
	Families []web.Option
	Names    map[int64]string
}

func (s *server) productList(c *web.Ctx) error {
	d := productListPage{F: web.NewForm(map[string]string{"q": c.Query("q"), "family": c.Query("family")}), Names: map[int64]string{}}
	rows, err := s.svc.Products(c.Query("q"), c.Query("family"), false)
	if err != nil {
		return err
	}
	all, err := s.svc.Products("", "", false)
	if err != nil {
		return err
	}
	for _, p := range all {
		d.Names[p.ID] = p.Code
	}
	if d.Families, err = s.familyOptions(); err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("products", "Products", d)
}

func readProduct(f *web.Form) domain.Product {
	return domain.Product{
		Code:   f.Text("code", "Code", 40, true),
		Name:   f.Text("name", "Name", 120, true),
		Family: f.Text("family", "Family", 60, false),
		Unit:   f.Text("unit", "Unit", 20, true),
		Price:  f.Float("price", "Price", 0.0001, maxPrice, true),
	}
}

func (s *server) productForm(f *web.Form, id int64) (formPage, error) {
	d := editPage(f, id, "/products", "product")
	var err error
	d.Products, err = s.productOptions(false, id)
	return d, err
}

func (s *server) productNew(c *web.Ctx) error {
	d, err := s.productForm(web.NewForm(map[string]string{"unit": "pcs"}), 0)
	if err != nil {
		return err
	}
	return c.Render("product_form", d.Title, d)
}

func (s *server) productEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.ProductByID(id)
	if err != nil {
		return err
	}
	v := map[string]string{"code": p.Code, "name": p.Name, "family": p.Family, "unit": p.Unit, "price": web.FormatFloat(p.Price), "from_id": web.IDString(p.FromID), "active": web.Checked(p.Active)}
	if p.FromID != 0 {
		v["share"] = web.FormatFloat(p.Share)
	}
	d, err := s.productForm(web.NewForm(v), id)
	if err != nil {
		return err
	}
	return c.Render("product_form", d.Title, d)
}

func (s *server) productCreate(c *web.Ctx) error { return s.productSave(c, 0) }

func (s *server) productUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.productSave(c, id)
}

func (s *server) productSave(c *web.Ctx, id int64) error {
	f := c.Form()
	p := readProduct(f)
	p.ID, p.FromID, p.Share, p.Active = id, f.ID("from_id", "Product before it", false), f.Float("share", "Share", 0, 1000, false), f.Bool("active") || id == 0
	if f.OK() {
		err := s.svc.SaveProduct(c.Actor(), p)
		if err == nil {
			return c.Redirect("/products", "ok", "Product saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.productForm(f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("product_form", d.Title, d)
}

type importPage struct {
	F       *web.Form
	Title   string
	Action  string
	Back    string
	Columns string
	Notes   []string
}

func productImportPage(f *web.Form) importPage {
	return importPage{F: f, Title: "Import products", Action: "/products/import", Back: "/products", Columns: "code,name,family,unit,price", Notes: []string{
		"The family may be empty or missing, the other columns are needed.",
		"A product with a known code is changed, others are added.",
		"The price adds up products that are sold in different units. The cost per unit works as well.",
	}}
}

func (s *server) productImport(c *web.Ctx) error {
	return c.Render("import", "Import products", productImportPage(web.NewForm(nil)))
}

func (s *server) productImportSave(c *web.Ctx) error {
	f := c.Form()
	added, changed, err := s.importProducts(c)
	if err == nil {
		return c.Redirect("/products", "ok", fmt.Sprintf("%d products added, %d changed.", added, changed))
	}
	if !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("import", "Import products", productImportPage(f))
}

func (s *server) importProducts(c *web.Ctx) (added, changed int, err error) {
	text, err := importText(c)
	if err != nil {
		return 0, 0, err
	}
	t, err := readTable(text, []string{"code", "name", "unit", "price"}, []string{"code", "name", "family", "unit", "price"})
	if err != nil {
		return 0, 0, err
	}
	var list []domain.Product
	for i := range t.rows {
		f := t.form(i)
		p := readProduct(f)
		if err := t.fault(i, f); err != nil {
			return 0, 0, err
		}
		list = append(list, p)
	}
	return s.svc.ImportProducts(c.Actor(), list)
}

// Regions.

func (s *server) regionList(c *web.Ctx) error {
	list, err := s.svc.Regions(false)
	if err != nil {
		return err
	}
	return c.Render("regions", "Regions", list)
}

func (s *server) regionNew(c *web.Ctx) error {
	d := editPage(web.NewForm(nil), 0, "/regions", "region")
	return c.Render("region_form", d.Title, d)
}

func (s *server) regionEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	r, err := s.svc.RegionByID(id)
	if err != nil {
		return err
	}
	d := editPage(web.NewForm(map[string]string{"code": r.Code, "name": r.Name, "active": web.Checked(r.Active)}), id, "/regions", "region")
	return c.Render("region_form", d.Title, d)
}

func (s *server) regionCreate(c *web.Ctx) error { return s.regionSave(c, 0) }

func (s *server) regionUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.regionSave(c, id)
}

func (s *server) regionSave(c *web.Ctx, id int64) error {
	f := c.Form()
	r := domain.Region{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 80, true), Active: f.Bool("active") || id == 0}
	r.ID = id
	if f.OK() {
		err := s.svc.SaveRegion(c.Actor(), r)
		if err == nil {
			return c.Redirect("/regions", "ok", "Region saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := editPage(f, id, "/regions", "region")
	return c.RenderInvalid("region_form", d.Title, d)
}

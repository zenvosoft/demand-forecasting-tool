// Command demand-forecasting-tool forecasts sales by product and region from the
// sales history and measures how good the forecasts were.
package main

import (
	"log"

	"zenvosoft.com/demand-forecasting-tool/internal/domain"
	"zenvosoft.com/demand-forecasting-tool/internal/handlers"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/auth"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/web"
	"zenvosoft.com/demand-forecasting-tool/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Demand Forecasting",
		Tagline:   "Estimate sales by product and region, and see how good the estimates were.",
		Accent:    "#0e7490",
		Port:      8131,
		RoleNames: map[string]string{auth.Operator: "Demand planner", auth.Supervisor: "Planning manager"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Sales history", Path: "/sales", Role: auth.Viewer},
			{Label: "Events", Path: "/events", Role: auth.Viewer},
			{Label: "Plans", Path: "/plans", Role: auth.Viewer},
			{Label: "Accuracy", Path: "/accuracy", Role: auth.Viewer},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Regions", Path: "/regions", Role: auth.Viewer},
			{Label: "Planning rules", Path: "/settings", Role: auth.Viewer},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}

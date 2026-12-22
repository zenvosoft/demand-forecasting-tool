# Demand Forecasting Tool

Estimates sales by product and region, month by month, and shows afterwards how good the estimates were. It is
made for brands and manufacturers whose planners need a number per product before production or purchasing
has to decide.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data, and by unit tests that compare every forecasting method with
numbers worked out by hand. It has not been used in production: test it with your own data first.

## Features

- **Eight methods**: last month, moving average, exponential smoothing, damped trend (Holt), same month last year,
  trend and season (Holt-Winters, additive and multiplicative) and sporadic demand (Croston with the
  Syntetos-Boylan correction).
- **A test instead of a belief**: each method forecasts the last months of every product and region again, with
  only the months known at that time. The one with the smallest error is taken, and all results stay visible.
- **Clean history**: an empty shelf or a one-time order can be corrected with a reason. Past promotions are taken
  out with their effect. The real sales are never overwritten by this.
- **Events**: promotions, price changes and listings raise or lower the forecast of a product in one or all regions.
- **New products** borrow a share of the history of a product before them until they have sales of their own.
- **Changes by hand** for single months, always with a reason and a name. The calculated number stays beside them.
- **Plans** are drafts until they are released. A released plan is frozen, which makes an honest comparison possible.
- **Accuracy** of released plans by product, family, region or month: error, bias, what the changes by hand
  brought, and whether the plan beat the simple guess “same as the last known month”.
- **Import** of products and sales from CSV, all lines or none, CSV export of sales, plans and accuracy.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8131. On the first start, the console prints a setup code for creating the
administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8131` | Address to listen on. Use `0.0.0.0:8131` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database. Back it up, or use "Download backup" |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Check the planning rules. The lead time matters most: how many months before a month its number must be fixed.
2. Enter the regions and import the products with a price.
3. Import the sales by month. One year is the least for a yearly pattern, three years are better.
4. Enter past promotions as events, and correct months in which something unusual happened.
5. Calculate a plan, look at the marked forecasts, change what you know better, and release it.
6. After each month, import its sales and start again at step 5.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Sales history | `/sales` | Viewer |
| Events | `/events` | Viewer |
| Plans | `/plans` | Viewer |
| Accuracy | `/accuracy` | Viewer |
| Products | `/products` | Viewer |
| Regions | `/regions` | Viewer |
| Planning rules | `/settings` | Viewer |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | See and export everything |
| Demand planner | Also import and correct sales, enter events, choose methods and change forecasts in a draft |
| Planning manager | Also edit products, regions and rules, and calculate, release and delete plans |
| Administrator | Also manage users and API tokens, see the audit trail and download backups |

## API

Create a token under API tokens and send it as `Authorization: Bearer TOKEN`.

    curl -X POST http://127.0.0.1:8131/api/v1/sales -H "Authorization: Bearer TOKEN" \
      -d '{"sales":[{"product":"A100","region":"N","month":"2026-03","quantity":120}]}'

    curl "http://127.0.0.1:8131/api/v1/forecast?month=2026-05&family=Juice" -H "Authorization: Bearer TOKEN"

Sales of a known month are replaced, so the same file can be sent twice. The forecast is that of the released plan
with the newest base month. `GET /api/v1/accuracy` takes `by` (product, family, region or month), `lag`, `from`
and `to`.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/sales` | Demand planner |
| GET | `/api/v1/forecast` | Viewer |
| GET | `/api/v1/accuracy` | Viewer |
<!-- /endpoints -->

## How the numbers are worked out

- **History used** = corrected quantity, or else sales ÷ (1 + events of that month). It starts with the first month
  that has a line. Later months without a line count as 0, and the plan marks such products.
- **Test**: with a lead time of 2 months and 6 test months, each of the last 6 months is forecast from the sales up to
  2 months before it. Parameters are chosen again each time by the smallest squared error.
- **WAPE** = sum of |forecast − sales| ÷ sum of sales × 100. **Bias** = sum of (forecast − sales) ÷ sum of sales × 100;
  above 0 means planned too much.
- **Choice**: the smallest average error wins, and the simpler method when two are equal. If a quarter of the
  months or more are without sales, the smallest squared error decides, because a forecast of 0 would win otherwise.
- **Forecast** = calculated value × (1 + events of the month), or the number entered by hand. Several events in one
  month are added up.
- **Range** = forecast ± 1.28 × RMSE of the test. It would hold 8 of 10 results if errors were normally
  distributed, and it does not grow for months further ahead, although they are less certain.
- **Accuracy** compares each month with the plan released that number of months before it. Quantities are
  weighted with the price. A plan that was calculated long after its base month is marked “in hindsight”.

The formulas are written out in `internal/domain/forecast.go`, with the examples in `forecast_test.go`.

## Limits

- Months only: there are no weekly or daily forecasts and no opening hours, weather or price models.
- The effect of an event is your estimate. The tool does not derive it from the data.
- Each product and region is forecast on its own. There is no top-down reconciliation with a budget.
- It does not plan stock, production or purchase orders. Export the forecast to the system that does.
- Money is one currency without conversion, with the price of today for all months.
- All data is held in memory. It is meant for some thousand combinations of product and region, not for millions.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->

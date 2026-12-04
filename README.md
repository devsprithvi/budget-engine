# Budget Engine

An internal pricing store for budgeting infrastructure and SaaS before
production. For each **category** (cache, feature flags, …) you record every
product and plan, with every pricing **denominator** (storage, requests, MAU,
seats, …). Then you pull clean, structured pricing from one place (UI, CSV or
REST API) and build the budget with your own formulas.

The calculator is an optional **filter, not a verdict**. It narrows plans
against a usage profile. Denominators you don't give a quantity for are *not
evaluated* (not priced, not limit-checked), which is different from 0. The
final choice is yours.

```
CUE catalog (source of truth) ──budget sync──▶ SQLite ──▶ web UI · REST API (/api/v1) · CLI
 schema/  catalog/  requirements/              budget.db    matrix, history, optional quote filter
```

## Quick start

```powershell
go build -o budget.exe ./cmd/budget
.\budget.exe vet                   # validate the catalog
.\budget.exe sync                  # load it into budget.db
.\budget.exe calc -req session-cache
.\budget.exe serve                 # http://127.0.0.1:8080 (syncs at startup)
```

## The model

| Concept | Where | What it is |
|---|---|---|
| Denominator | `catalog/denominators.cue` | A unit something is charged or capped on, with its unit and aggregation (`monthly_total`, `peak`, `average`). |
| Category | `catalog/categories.cue` | A problem space plus the list of denominators every plan in it **must** declare. |
| Product | `catalog/products/<category>/<id>.cue` | Vendor, hosting model, pricing URL, `last_verified`, `status`, plans, dependencies. |
| Offering | inside a product | A plan: base monthly fee, optional minimum spend, and one price term per denominator. |
| Requirement | `requirements/*.cue` | Usage quantities for some or all of the category's denominators, plus an optional monthly budget. Left-out keys are not evaluated. |

### Price modes (one per denominator per plan)

| Mode | Meaning | Example |
|---|---|---|
| `metered` | Pay per unit beyond `free`. Use `rate_usd` + `per`, or graduated `tiers`. Optional `limit`. | `{mode: "metered", rate_usd: 0.20, per: 100000}` |
| `cap` | Included up to `limit`. Going over makes the plan infeasible. | `{mode: "cap", limit: 1}` |
| `unlimited` | Included, with no charge and no limit. | `{mode: "unlimited"}` |
| `unsupported` | The plan can't provide it. Infeasible if usage > 0. | `{mode: "unsupported"}` |
| `unknown` | Not researched yet. Quotes are marked incomplete. | `{mode: "unknown"}` |

**Pricing never skips a denominator.** CUE rejects any plan that leaves out a
denominator its category tracks. If the vendor doesn't publish a value, write
`unknown`. The gap then shows up in the research-coverage bar on the dashboard
instead of disappearing.

**Usage may be partial.** A requirement or calculator input can leave a
denominator out. That denominator is then *not evaluated*: it isn't priced or
limit-checked, and every quote lists it under `not_evaluated`. An explicit `0`
means "we need none", which still matters for things like `unsupported`.

Tiered example: the first 1M billable units cost $0.10 per 1k, everything after costs $0.05 per 1k:

```cue
flag_evaluations: {mode: "metered", per: 1000, tiers: [
	{up_to: 1000000, rate_usd: 0.10},
	{rate_usd: 0.05},
]}
```

## Editing from the UI

**Manage** (top nav) lists everything with add/edit buttons. Product, category
and requirement pages also have Edit/Delete buttons, and the calculator has
*Save as requirement*.

Every form writes to the CUE files. It does not write to the database directly:

1. The entity is written back into the file that declares it. Only that entity's
   block is replaced, so other entities and comments in the file stay put.
   New products go to `catalog/products/<category>/<id>.cue`, new requirements
   to `requirements/<id>.cue`, and new categories and denominators are appended
   to the existing shared file.
2. The whole catalog is re-validated, exactly like `budget vet`. If it fails,
   **every touched file is restored** and the form shows the error with what
   you typed still filled in.
3. On success, the database is re-synced and price history records the change.

How the forms behave:
- Product id, category id, requirement id and denominator key can't be changed
  after creation.
- Comments *inside* an entity's block are dropped when that entity is saved. Use
  the `notes` / `note` fields instead.
- Adding a denominator to a category fills it in as `unknown` on that category's
  plans and as `0` on its requirements. Removing one strips it from them. Both
  happen in the same atomic save.
- Deletes are refused while something still depends on the entity, for example
  a category that still has products or a denominator a category still tracks.
- An entity declared across several files can't be edited in the UI; the form
  tells you which files to edit by hand.

The editing code is in `internal/editor` (file splicing + rollback, with tests),
`internal/catalog/encode.go` (Go → CUE) and `internal/web/forms.go`.

## Researching a new product

```powershell
.\budget.exe scaffold -category feature_flags -id aws-appconfig -name "AWS AppConfig" -vendor AWS -hosting cloud_provider -url https://aws.amazon.com/systems-manager/pricing/
```

This writes `catalog/products/feature_flags/aws_appconfig.cue` with every
denominator set to `unknown`. Replace each one with the vendor's real terms,
set `last_verified`, and change `status` to `"verified"` once checked.

Use `dependencies` for products that need something else to work, for
example a flag service that needs a CDN or a log sink. When you set
`est_monthly_usd` on a dependency, it's added to quote totals.

## Web UI

- **Overview**: categories, research coverage, requirements, catalog health (draft and stale prices, unknowns), and a *Sync from CUE* button.
- **Category**: a table of every plan × every denominator, with CSV export.
- **Calculator**: enter usage (`3M`, `1.5k` and so on) or pick a preset. You get ranked quotes with per-denominator breakdowns, cap utilisation, a growth table from 0.5× to 10×, and a CUE snippet for saving the profile as a requirement.
- **Product**: every plan's terms, dependencies, and **price history**. Each sync records a snapshot whenever a plan's terms change.

The templates and CSS are embedded in the binary with `go:embed`, so there's no
separate frontend build.

## REST API

JSON at `/api/v1`, no auth (local only). `GET /api/v1` describes itself: what
Budget Engine is, the concepts, the cost formula and every endpoint. The full
contract is `GET /api/v1/openapi.json` (OpenAPI 3.1, embedded in the binary),
and the **API** page in the UI renders it as readable docs.

| Need | Call |
|---|---|
| Everything at once | `GET /api/v1/catalog` |
| A category as a flat table for your own formulas | `GET /api/v1/categories/{id}/matrix` (`?format=csv` too) |
| Products, filtered | `GET /api/v1/products?category=cache&hosting=managed,self_hosted&status=verified` |
| One product / its price history | `GET /api/v1/products/{id}`, `GET /api/v1/products/{id}/history` |
| Optional filter over a usage profile | `POST /api/v1/quote` with `{"category":"cache","usage":{"requests":3000000},"filter":{"hosting":["managed"]},"multipliers":[1,10]}` |
| Save researched pricing | `PUT /api/v1/products/{id}` (also categories, denominators, requirements) |
| Remove | `DELETE` on the same paths |

Writes go through the same path as the UI forms: edit that entity's block in
its CUE file, re-validate the whole catalog, **restore the files and return
422** if invalid, otherwise re-sync SQLite. Unknown JSON fields are rejected
(400), deletes that would orphan something return 409, and missing entities
return 404. `internal/web/api_test.go` checks that every route is documented
in the spec and the reverse.

```powershell
Invoke-RestMethod http://127.0.0.1:8080/api/v1/categories/cache/matrix
Invoke-RestMethod -Method Post http://127.0.0.1:8080/api/v1/quote -ContentType application/json `
  -Body '{"category":"cache","usage":{"storage_gb":0.5,"requests":3000000}}'
```

## Publishing on GitHub Pages (read-only site)

`budget export` writes a static copy of the app into `dist/`. You can host it
anywhere that serves files, with no server and no database. It contains:

- every page: overview, category tables, product pages with price history, API docs
- the calculator, running the same Go cost engine compiled to WebAssembly in the browser
- the API as static files: each `GET` endpoint plus `.json`, such as
  `api/v1/catalog.json`, `api/v1/categories/cache/matrix.json` (also
  `matrix.csv`), `api/v1/products/{id}.json` and `api/v1/index.json`

Writes (forms, `PUT`/`DELETE`) don't exist on the static site. To change
prices, edit the `.cue` files on GitHub or use the local app, then push.

```powershell
.\budget.exe export -base /budget-engine/ -serve 127.0.0.1:8090   # preview at http://127.0.0.1:8090/budget-engine/
```

`-base` is the URL path the site is served under. A GitHub project page is
served at `https://<user>.github.io/<repo>/`, so use `-base /<repo>/`. For a
user page or a custom domain, use `/`.

**Automatic publishing.** `.github/workflows/pages.yml` runs on every push to
`main`. It runs the tests, then `budget vet`, which stops an invalid catalog
from ever being published. Then it runs `budget export` and deploys to Pages.
One-time setup in the repository: **Settings → Pages → Source: GitHub
Actions**.

Things to know:

- GitHub Pages is free for public repositories. For private ones it needs a
  paid plan, and the published site is still public unless you're on
  Enterprise Cloud.
- Price history on the site comes from `budget.db`, which the workflow keeps
  in the Actions cache between runs. GitHub evicts a cache that isn't used for
  7 days. If that happens, the on-site history restarts from current prices.
  The git history of `catalog/` always keeps the full record.

## Storage

SQLite via `modernc.org/sqlite`: pure Go, no CGO. The schema is plain SQL in
`internal/store/schema.sql`. Catalog tables are rebuilt from CUE on every sync.
`offering_snapshots` and `sync_runs` are append-only history. To move to
Postgres, swap the driver and change `?` placeholders to `$n`.

## Layout

```
cmd/budget/            CLI: vet, sync, calc, serve, export, scaffold
cmd/wasm/              the calculator compiled to WebAssembly for the static site
internal/ui/           embedded templates + assets, calculator page logic, static link rewriting
.github/workflows/     pages.yml: test, vet, export, deploy to GitHub Pages
internal/catalog/      model, CUE loader, checks, scaffold
internal/engine/       cost engine (+ tests)
internal/format/       money / quantity / price-term formatting
internal/store/        SQLite schema, sync, load, history
internal/web/          UI handlers, REST API (api.go, api/openapi.json), shared write ops, static export
schema/schema.cue      the CUE schema: shapes, modes, completeness rules
catalog/               denominators, categories, products
requirements/          usage profiles
```

Requires Go 1.24+ and CUE v0.18 syntax (postfix aliases such as `[string]~(K,_)`).

// Package store persists the catalog in SQLite via database/sql.
package store

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"budgetengine/internal/catalog"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

type SyncResult struct {
	Products  int
	Offerings int
	Changed   []string // "product/offering" whose terms are new or changed
}

// Sync replaces the catalog tables with c and records price history.
func (s *Store) Sync(c *catalog.Catalog, sourceHash string) (SyncResult, error) {
	var res SyncResult
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	for _, t := range []string{"price_tiers", "prices", "dependencies", "offerings", "products",
		"requirement_usage", "requirements", "category_denominators", "categories", "denominators"} {
		if _, err := tx.Exec("DELETE FROM " + t); err != nil {
			return res, err
		}
	}

	exec := func(q string, args ...any) {
		if err == nil {
			_, err = tx.Exec(q, args...)
		}
	}

	for _, d := range c.Denominators {
		exec(`INSERT INTO denominators VALUES (?,?,?,?)`, d.Key, d.Unit, d.Aggregation, d.Description)
	}
	for _, cat := range c.Categories {
		exec(`INSERT INTO categories VALUES (?,?,?)`, cat.ID, cat.Name, cat.Description)
		for i, d := range cat.Denominators {
			exec(`INSERT INTO category_denominators VALUES (?,?,?)`, cat.ID, d, i)
		}
	}
	for _, p := range c.Products {
		exec(`INSERT INTO products VALUES (?,?,?,?,?,?,?,?,?)`,
			p.ID, p.Name, p.Vendor, p.Category, p.Hosting, p.PricingURL, p.LastVerified, p.Status, p.Notes)
		for i, d := range p.Dependencies {
			exec(`INSERT INTO dependencies VALUES (?,?,?,?,?,?)`, p.ID, i, d.Product, d.Offering, d.Reason, d.EstMonthlyUSD)
		}
		for _, o := range p.Offerings {
			res.Offerings++
			feats, _ := json.Marshal(nonNil(o.Features))
			exec(`INSERT INTO offerings VALUES (?,?,?,?,?,?,?,?)`,
				p.ID, o.ID, o.Name, o.BaseMonthlyUSD, o.MinMonthlyUSD, o.Billing, o.Notes, string(feats))
			for key, pr := range o.Denominators {
				var free, per any
				if pr.Mode == catalog.ModeMetered {
					free, per = pr.Free, pr.Per
				}
				var onExceed any
				if pr.OnExceed != "" {
					onExceed = pr.OnExceed
				}
				exec(`INSERT INTO prices VALUES (?,?,?,?,?,?,?,?,?,?)`,
					p.ID, o.ID, key, pr.Mode, free, per, pr.RateUSD, pr.Limit, onExceed, pr.Note)
				for i, t := range pr.Tiers {
					exec(`INSERT INTO price_tiers VALUES (?,?,?,?,?,?)`, p.ID, o.ID, key, i, t.UpTo, t.RateUSD)
				}
			}

			body, _ := json.Marshal(o) // map keys marshal sorted: stable hash
			sum := sha256.Sum256(body)
			hash := hex.EncodeToString(sum[:])[:16]
			var seen int
			if err == nil {
				err = tx.QueryRow(`SELECT COUNT(*) FROM offering_snapshots WHERE product_id=? AND offering_id=? AND hash=?`,
					p.ID, o.ID, hash).Scan(&seen)
			}
			if seen == 0 {
				res.Changed = append(res.Changed, p.ID+"/"+o.ID)
			}
			exec(`INSERT INTO offering_snapshots VALUES (?,?,?,?,?,?,?)
			      ON CONFLICT (product_id, offering_id, hash) DO UPDATE SET last_seen=excluded.last_seen, last_verified=excluded.last_verified`,
				p.ID, o.ID, hash, string(body), p.LastVerified, now, now)
		}
	}
	for _, r := range c.Requirements {
		exec(`INSERT INTO requirements VALUES (?,?,?,?,?)`, r.ID, r.Name, r.Category, r.Description, r.MaxMonthlyUSD)
		for k, q := range r.Usage {
			exec(`INSERT INTO requirement_usage VALUES (?,?,?)`, r.ID, k, q)
		}
	}
	res.Products = len(c.Products)
	sort.Strings(res.Changed)
	exec(`INSERT INTO sync_runs (synced_at, source_hash, products, offerings, changed) VALUES (?,?,?,?,?)`,
		now, sourceHash, res.Products, res.Offerings, len(res.Changed))
	if err != nil {
		return res, err
	}
	return res, tx.Commit()
}

// Load reads the whole catalog back from the database.
func (s *Store) Load() (*catalog.Catalog, error) {
	c := catalog.New()
	q := func(query string, scan func(*sql.Rows) error) error {
		rows, err := s.db.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}

	steps := []struct {
		query string
		scan  func(*sql.Rows) error
	}{
		{`SELECT key, unit, aggregation, description FROM denominators`, func(r *sql.Rows) error {
			var d catalog.Denominator
			err := r.Scan(&d.Key, &d.Unit, &d.Aggregation, &d.Description)
			c.Denominators[d.Key] = d
			return err
		}},
		{`SELECT id, name, description FROM categories`, func(r *sql.Rows) error {
			var cat catalog.Category
			err := r.Scan(&cat.ID, &cat.Name, &cat.Description)
			c.Categories[cat.ID] = cat
			return err
		}},
		{`SELECT category_id, denominator_key FROM category_denominators ORDER BY category_id, position`, func(r *sql.Rows) error {
			var id, key string
			err := r.Scan(&id, &key)
			cat := c.Categories[id]
			cat.Denominators = append(cat.Denominators, key)
			c.Categories[id] = cat
			return err
		}},
		{`SELECT id, name, vendor, category_id, hosting, pricing_url, last_verified, status, notes FROM products`, func(r *sql.Rows) error {
			var p catalog.Product
			err := r.Scan(&p.ID, &p.Name, &p.Vendor, &p.Category, &p.Hosting, &p.PricingURL, &p.LastVerified, &p.Status, &p.Notes)
			p.Offerings = map[string]catalog.Offering{}
			c.Products[p.ID] = p
			return err
		}},
		{`SELECT product_id, depends_on, offering_id, reason, est_monthly_usd FROM dependencies ORDER BY product_id, seq`, func(r *sql.Rows) error {
			var pid string
			var d catalog.Dependency
			err := r.Scan(&pid, &d.Product, &d.Offering, &d.Reason, &d.EstMonthlyUSD)
			p := c.Products[pid]
			p.Dependencies = append(p.Dependencies, d)
			c.Products[pid] = p
			return err
		}},
		{`SELECT product_id, id, name, base_monthly_usd, min_monthly_usd, billing, notes, features FROM offerings`, func(r *sql.Rows) error {
			var pid, feats string
			var o catalog.Offering
			if err := r.Scan(&pid, &o.ID, &o.Name, &o.BaseMonthlyUSD, &o.MinMonthlyUSD, &o.Billing, &o.Notes, &feats); err != nil {
				return err
			}
			_ = json.Unmarshal([]byte(feats), &o.Features)
			o.Denominators = map[string]catalog.Price{}
			c.Products[pid].Offerings[o.ID] = o
			return nil
		}},
		{`SELECT product_id, offering_id, denominator_key, mode, free_qty, per_qty, rate_usd, limit_qty, on_exceed, note FROM prices`, func(r *sql.Rows) error {
			var pid, oid, key string
			var pr catalog.Price
			var free, per sql.NullFloat64
			var onExceed sql.NullString
			if err := r.Scan(&pid, &oid, &key, &pr.Mode, &free, &per, &pr.RateUSD, &pr.Limit, &onExceed, &pr.Note); err != nil {
				return err
			}
			pr.Free, pr.Per, pr.OnExceed = free.Float64, per.Float64, onExceed.String
			c.Products[pid].Offerings[oid].Denominators[key] = pr
			return nil
		}},
		{`SELECT product_id, offering_id, denominator_key, up_to, rate_usd FROM price_tiers ORDER BY product_id, offering_id, denominator_key, seq`, func(r *sql.Rows) error {
			var pid, oid, key string
			var t catalog.Tier
			if err := r.Scan(&pid, &oid, &key, &t.UpTo, &t.RateUSD); err != nil {
				return err
			}
			den := c.Products[pid].Offerings[oid].Denominators
			pr := den[key]
			pr.Tiers = append(pr.Tiers, t)
			den[key] = pr
			return nil
		}},
		{`SELECT id, name, category_id, description, max_monthly_usd FROM requirements`, func(r *sql.Rows) error {
			var rq catalog.Requirement
			err := r.Scan(&rq.ID, &rq.Name, &rq.Category, &rq.Description, &rq.MaxMonthlyUSD)
			rq.Usage = map[string]float64{}
			c.Requirements[rq.ID] = rq
			return err
		}},
		{`SELECT requirement_id, denominator_key, quantity FROM requirement_usage`, func(r *sql.Rows) error {
			var id, key string
			var qty float64
			err := r.Scan(&id, &key, &qty)
			c.Requirements[id].Usage[key] = qty
			return err
		}},
	}
	for _, st := range steps {
		if err := q(st.query, st.scan); err != nil {
			return nil, fmt.Errorf("load: %w", err)
		}
	}
	return c, nil
}

type Snapshot struct {
	OfferingID   string           `json:"offering_id"`
	Hash         string           `json:"hash"`
	LastVerified string           `json:"last_verified"`
	FirstSeen    string           `json:"first_seen"`
	LastSeen     string           `json:"last_seen"`
	Offering     catalog.Offering `json:"offering"`
}

// History returns every recorded version of a product's offerings, oldest first.
func (s *Store) History(productID string) ([]Snapshot, error) {
	rows, err := s.db.Query(`SELECT offering_id, hash, last_verified, first_seen, last_seen, body
		FROM offering_snapshots WHERE product_id=? ORDER BY offering_id, first_seen`, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		var sn Snapshot
		var body string
		if err := rows.Scan(&sn.OfferingID, &sn.Hash, &sn.LastVerified, &sn.FirstSeen, &sn.LastSeen, &body); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(body), &sn.Offering)
		out = append(out, sn)
	}
	return out, rows.Err()
}

type SyncRun struct {
	At         string `json:"at"`
	SourceHash string `json:"source_hash"`
	Products   int    `json:"products"`
	Offerings  int    `json:"offerings"`
	Changed    int    `json:"changed"`
}

// LastSync returns the most recent sync, or nil if the database is empty.
func (s *Store) LastSync() (*SyncRun, error) {
	var r SyncRun
	err := s.db.QueryRow(`SELECT synced_at, source_hash, products, offerings, changed FROM sync_runs ORDER BY id DESC LIMIT 1`).
		Scan(&r.At, &r.SourceHash, &r.Products, &r.Offerings, &r.Changed)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

-- Budget Engine store. Plain SQL (SQLite dialect, portable to Postgres/MySQL
-- with minor type tweaks). Catalog tables are rebuilt from CUE on every sync;
-- offering_snapshots and sync_runs are append-only history.

CREATE TABLE IF NOT EXISTS denominators (
    key          TEXT PRIMARY KEY,
    unit         TEXT NOT NULL,
    aggregation  TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS categories (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS category_denominators (
    category_id      TEXT NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    denominator_key  TEXT NOT NULL,
    position         INTEGER NOT NULL,
    PRIMARY KEY (category_id, denominator_key)
);

CREATE TABLE IF NOT EXISTS products (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL,
    vendor         TEXT NOT NULL,
    category_id    TEXT NOT NULL,
    hosting        TEXT NOT NULL,
    pricing_url    TEXT NOT NULL,
    last_verified  TEXT NOT NULL,
    status         TEXT NOT NULL,
    notes          TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS offerings (
    product_id        TEXT NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    id                TEXT NOT NULL,
    name              TEXT NOT NULL,
    base_monthly_usd  REAL NOT NULL,
    min_monthly_usd   REAL,
    billing           TEXT NOT NULL,
    notes             TEXT NOT NULL DEFAULT '',
    features          TEXT NOT NULL DEFAULT '[]',  -- JSON array
    PRIMARY KEY (product_id, id)
);

-- One row per (offering, denominator): the full price terms.
CREATE TABLE IF NOT EXISTS prices (
    product_id       TEXT NOT NULL,
    offering_id      TEXT NOT NULL,
    denominator_key  TEXT NOT NULL,
    mode             TEXT NOT NULL,   -- metered | cap | unlimited | unsupported | unknown
    free_qty         REAL,
    per_qty          REAL,
    rate_usd         REAL,
    limit_qty        REAL,
    on_exceed        TEXT,
    note             TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (product_id, offering_id, denominator_key),
    FOREIGN KEY (product_id, offering_id) REFERENCES offerings(product_id, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS price_tiers (
    product_id       TEXT NOT NULL,
    offering_id      TEXT NOT NULL,
    denominator_key  TEXT NOT NULL,
    seq              INTEGER NOT NULL,
    up_to            REAL,            -- NULL = open-ended last tier
    rate_usd         REAL NOT NULL,
    PRIMARY KEY (product_id, offering_id, denominator_key, seq),
    FOREIGN KEY (product_id, offering_id, denominator_key)
        REFERENCES prices(product_id, offering_id, denominator_key) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS dependencies (
    product_id       TEXT NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    seq              INTEGER NOT NULL,
    depends_on       TEXT NOT NULL,
    offering_id      TEXT NOT NULL DEFAULT '',
    reason           TEXT NOT NULL,
    est_monthly_usd  REAL,
    PRIMARY KEY (product_id, seq)
);

CREATE TABLE IF NOT EXISTS requirements (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    category_id      TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    max_monthly_usd  REAL
);

CREATE TABLE IF NOT EXISTS requirement_usage (
    requirement_id   TEXT NOT NULL REFERENCES requirements(id) ON DELETE CASCADE,
    denominator_key  TEXT NOT NULL,
    quantity         REAL NOT NULL,
    PRIMARY KEY (requirement_id, denominator_key)
);

-- Price history: a new row whenever an offering's terms change.
CREATE TABLE IF NOT EXISTS offering_snapshots (
    product_id     TEXT NOT NULL,
    offering_id    TEXT NOT NULL,
    hash           TEXT NOT NULL,
    body           TEXT NOT NULL,   -- JSON of the offering
    last_verified  TEXT NOT NULL,
    first_seen     TEXT NOT NULL,
    last_seen      TEXT NOT NULL,
    PRIMARY KEY (product_id, offering_id, hash)
);

CREATE TABLE IF NOT EXISTS sync_runs (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    synced_at    TEXT NOT NULL,
    source_hash  TEXT NOT NULL,
    products     INTEGER NOT NULL,
    offerings    INTEGER NOT NULL,
    changed      INTEGER NOT NULL
);

-- The demo market-data database (spec §29.3): a small, entirely fictional
-- set of instruments, daily prices and trades for the data tutorials. The
-- numbers come from fixed formulas, so every install has the same data.

CREATE TABLE instruments (
    symbol   text PRIMARY KEY,
    name     text NOT NULL,
    sector   text NOT NULL,
    currency text NOT NULL
);

INSERT INTO instruments (symbol, name, sector, currency) VALUES
    ('FJRD', 'Fjord Shipping', 'Industrials', 'NOK'),
    ('GLCR', 'Glacier Water', 'Utilities', 'EUR'),
    ('ICEB', 'Iceberg Analytics', 'Technology', 'USD'),
    ('KRIL', 'Krill Foods', 'Consumer', 'NOK'),
    ('NRTH', 'Northern Lights Energy', 'Energy', 'CAD'),
    ('PNGN', 'Penguin Logistics', 'Industrials', 'GBP'),
    ('SEAL', 'Seal Insurance', 'Financials', 'GBP'),
    ('TNDR', 'Tundra Mining', 'Materials', 'CAD');

CREATE TABLE prices (
    symbol text    NOT NULL REFERENCES instruments,
    day    date    NOT NULL,
    open   numeric(12, 2) NOT NULL,
    close  numeric(12, 2) NOT NULL,
    volume bigint  NOT NULL,
    PRIMARY KEY (symbol, day)
);

-- 250 weekdays from 2026-01-01, each instrument drifting on its own curve.
INSERT INTO prices (symbol, day, open, close, volume)
SELECT i.symbol, d.day,
       round((50 + 10 * i.n + 8 * sin(d.k / (7.0 + i.n)) + d.k * 0.02 * (i.n - 4))::numeric, 2),
       round((50 + 10 * i.n + 8 * sin((d.k + 0.6) / (7.0 + i.n)) + d.k * 0.02 * (i.n - 4))::numeric, 2),
       100000 + ((d.k * 7919 + i.n * 104729) % 90000)
FROM (SELECT symbol, row_number() OVER (ORDER BY symbol) AS n FROM instruments) i,
     (SELECT day::date, row_number() OVER (ORDER BY day) AS k
      FROM generate_series('2026-01-01'::date, '2026-12-31'::date, interval '1 day') AS day
      WHERE extract(isodow FROM day) < 6 LIMIT 250) d;

CREATE TABLE trades (
    id       bigint PRIMARY KEY,
    symbol   text   NOT NULL REFERENCES instruments,
    day      date   NOT NULL,
    side     text   NOT NULL CHECK (side IN ('buy', 'sell')),
    quantity int    NOT NULL,
    price    numeric(12, 2) NOT NULL,
    desk     text   NOT NULL
);

INSERT INTO trades (id, symbol, day, side, quantity, price, desk)
SELECT t, p.symbol, p.day, CASE WHEN t % 3 = 0 THEN 'sell' ELSE 'buy' END,
       100 * (1 + t % 17), p.close, (ARRAY['Arctic', 'Polar', 'Tundra'])[1 + t % 3]
FROM generate_series(1, 2000) AS t
JOIN LATERAL (SELECT symbol, day, close FROM prices ORDER BY symbol, day OFFSET (t * 37) % 2000 LIMIT 1) p ON true;

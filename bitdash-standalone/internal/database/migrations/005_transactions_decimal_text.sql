-- Valores monetários e quantidades passam a ser gravados como TEXT contendo
-- um decimal exato (ex: "0.00012345"), evitando erros de arredondamento de
-- ponto flutuante (REAL). Os valores existentes são convertidos.
CREATE TABLE transactions_new (
  id TEXT PRIMARY KEY,
  asset_id TEXT NOT NULL,
  transaction_type TEXT NOT NULL CHECK (transaction_type IN ('ENTRY', 'WITHDRAWAL')),
  transaction_date TEXT NOT NULL,
  quantity TEXT NOT NULL,
  unit_price TEXT,
  total_value TEXT,
  fee_amount TEXT,
  fee_currency TEXT,
  notes TEXT,
  source TEXT,
  status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'CANCELED')),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  FOREIGN KEY (asset_id) REFERENCES assets(id)
);

INSERT INTO transactions_new
SELECT id, asset_id, transaction_type, transaction_date,
       CAST(quantity AS TEXT), CAST(unit_price AS TEXT), CAST(total_value AS TEXT),
       CAST(fee_amount AS TEXT), fee_currency, notes, source, status, created_at, updated_at
FROM transactions;

DROP TABLE transactions;
ALTER TABLE transactions_new RENAME TO transactions;

CREATE INDEX IF NOT EXISTS idx_transactions_asset_id ON transactions(asset_id);
CREATE INDEX IF NOT EXISTS idx_transactions_date ON transactions(transaction_date);
CREATE INDEX IF NOT EXISTS idx_transactions_type ON transactions(transaction_type);
CREATE INDEX IF NOT EXISTS idx_transactions_status ON transactions(status);

-- Busca de ativos por símbolo sem diferenciar maiúsculas/minúsculas.
CREATE UNIQUE INDEX IF NOT EXISTS idx_assets_symbol_nocase ON assets(symbol COLLATE NOCASE);

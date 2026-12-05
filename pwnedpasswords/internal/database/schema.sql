-- Comments inside a CREATE statement are stored with the schema, so editing one
-- marks every existing database as outdated. Keep them above each statement.

-- Breached passwords recovered from candidates, keyed by their 20-byte SHA-1 hash.
-- The hash joins against pwnedcache's hashes table, which holds the only breach count.
-- WITHOUT ROWID makes the hash the physical key: one B-tree, stored once.
CREATE TABLE IF NOT EXISTS passwords (
  hash     BLOB PRIMARY KEY CHECK (length(hash) = 20),
  password TEXT NOT NULL
) STRICT, WITHOUT ROWID;

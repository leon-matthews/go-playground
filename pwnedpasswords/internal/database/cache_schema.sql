-- Read-only source table living in the sibling pwnedcache database.
-- Declared here only so sqlc can type queries against it; never created by this tool.
CREATE TABLE hashes (
  hash  BLOB    PRIMARY KEY CHECK (length(hash) = 20),
  count INTEGER NOT NULL CHECK (count > 0)
) STRICT, WITHOUT ROWID;

-- Comments inside a CREATE statement are stored with the schema, so editing one
-- marks every existing database as outdated. Keep them above each statement.

-- Download metadata for each 5-character lowercase hexadecimal prefix.
-- updated is the Unix time in seconds of the last download; etag is NULL when upstream sent none.
CREATE TABLE IF NOT EXISTS prefixes (
  prefix  TEXT    PRIMARY KEY CHECK (length(prefix) = 5 AND prefix NOT GLOB '*[^0-9a-f]*'),
  updated INTEGER NOT NULL,
  etag    TEXT
) STRICT, WITHOUT ROWID;

-- Full 20-byte SHA-1 of each password, and its breach count
CREATE TABLE IF NOT EXISTS hashes (
  hash  BLOB    PRIMARY KEY CHECK (length(hash) = 20),
  count INTEGER NOT NULL CHECK (count > 0)
) STRICT, WITHOUT ROWID;

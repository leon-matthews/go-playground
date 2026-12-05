-- name: PrefixStored :one
SELECT EXISTS (SELECT 1 FROM prefixes WHERE prefix = ?);

-- name: GetEtags :many
SELECT prefix, etag FROM prefixes;

-- name: UpsertPrefix :exec
INSERT INTO prefixes (prefix, updated, etag) VALUES (?, ?, ?)
ON CONFLICT(prefix) DO UPDATE SET
  updated = excluded.updated,
  etag = excluded.etag;

-- name: InsertHash :exec
INSERT INTO hashes (hash, count) VALUES (?, ?);

-- name: GetHashCount :one
SELECT count FROM hashes WHERE hash = ?;

-- name: DeleteHashRange :exec
DELETE FROM hashes WHERE hash BETWEEN sqlc.arg(lower) AND sqlc.arg(upper);

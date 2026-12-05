-- name: GetHashCount :one
SELECT count FROM hashes WHERE hash = ?;

-- name: InsertPassword :execrows
INSERT INTO passwords (hash, password) VALUES (?, ?)
ON CONFLICT(hash) DO NOTHING;

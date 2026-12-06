# Plan: one breach count, two files

## Problem

- `passwords.count` is a copy of `hashes.count`, taken when the password was checked. HIBP
  counts only rise, so the copies go stale; they are refreshed only when the same password is
  checked again, and `merge` deliberately keeps old counts. Exports rank by these stale counts.
- There is no way to tell how many of the top-N breached hashes have a known password, so the
  deny list's coverage is unknown.

## Decision

Keep two database files, but store the breach count only once, in pwnedcache's `hashes` table.
pwnedpasswords records which password belongs to each hash, and joins against `hashes` with
SQLite's `ATTACH DATABASE` whenever it needs a count.

A single shared file was rejected, because:

1. pwnedcache's refresh deletes and reinserts each prefix's hash range, which would erase a
   `password` column. Preserving it needs an upsert refresh, which may be slower.
2. Writing to `pwnedcache.db` changes its size and modification time, so the filter would go
   stale after every `wordlist` or `bruteforce` run.
3. Both tools would write one file, so they could no longer run at once, and the public
   pwnedcache would carry a column only the private pwnedpasswords uses.

With two files, pwnedcache needs no changes, the filter fingerprint keeps working, and the
recovered passwords never enter the publishable tool's file.

## Schema

```sql
CREATE TABLE IF NOT EXISTS passwords (
  hash     BLOB PRIMARY KEY,  -- 20-byte SHA-1 of password, the join key into hashes
  password TEXT NOT NULL
) WITHOUT ROWID;
```

- No count column: counts always come from `cache.hashes`.
- Set `PRAGMA user_version`, and refuse a database with the old schema with a clear message.
  `CREATE TABLE IF NOT EXISTS` would otherwise accept the old table shape silently.

## Command changes

- `wordlist`, `bruteforce`: the checker already computes the hash. A hit in `hashes` (still the
  "is it breached" test) inserts `(hash, password)` with `ON CONFLICT DO NOTHING`. The batch
  writer's `Upsert` goes away, leaving only `Insert`.
- `export`: attaches `pwnedcache.db` read-only and ranks by the current count:

  ```sql
  SELECT p.password, h.count
  FROM passwords AS p JOIN cache.hashes AS h USING (hash)
  ORDER BY h.count DESC LIMIT ?;
  ```

  The scan of `passwords` runs in hash order, so the lookups into `hashes` sweep forward
  through the file rather than jumping about. `export` now needs `pwnedcache.db` as well.
- `export --format csv` and `merge`: the CSV backup keeps its `password,count` shape. `merge`
  computes each hash and ignores the count column, which is informational only.
- New coverage report (name to be decided): of the top N hashes by count, how many have a known
  password. It needs one full scan of the 2 billion `hashes` rows, which takes several minutes:

  ```sql
  SELECT count(*), count(p.password)
  FROM (SELECT hash FROM cache.hashes ORDER BY count DESC LIMIT ?) AS top
  LEFT JOIN passwords AS p USING (hash);
  ```

## Implementation notes

- `ATTACH` applies per connection. The `DB` pool holds a single connection, so attach once
  after opening, through the `database` package, and keep the attach inside it.
- Attach with a `file:` URI and `mode=ro`, so pwnedpasswords can never write to the cache.
- The `Cache` handle stays for the checker's many concurrent lookups. Only `DB` attaches.

## Migration

The existing CSV round trip already does this:

```
pwnedpasswords -d old.db export --format csv > backup.csv
pwnedpasswords -d new.db merge backup.csv
```

- 579 million rows to hash on the way in.
- The file grows from 9.6 GB to an estimated 18-20 GB, mostly the 20-byte hash per row.

## Open questions

- Name and flags for the coverage report.
- Whether an index on `hashes(count)` is worth tens of GB in pwnedcache's file, to make exports
  and coverage instant. Probably not, as both are run rarely.
- README updates: the new schema, `export` needing `pwnedcache.db`, and the coverage report.

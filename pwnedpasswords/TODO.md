# TODO

## Coverage report

There is no way to tell how many of the top-N breached hashes have a known password, so the
deny list's coverage is unknown. Add a report, name and flags to be decided: of the top N hashes
by count, how many have a known password. It needs one full scan of the 2 billion `hashes` rows,
which takes several minutes:

```sql
SELECT count(*), count(p.password)
FROM (SELECT hash FROM cache.hashes ORDER BY count DESC LIMIT ?) AS top
LEFT JOIN passwords AS p USING (hash);
```

Open question: whether an index on `hashes(count)` is worth tens of GB in pwnedcache's file, to
make `export` and the coverage report instant. Probably not, as both are run rarely.

## Filter freshness by sampling

`openFilter` judges the filter by how long the pwnedcache has kept changing since the build,
warning from 14 days and refusing beyond 60. That is only a proxy. What matters is hashes added
since the build: the filter reports them as absent, so `Check` skips their candidates without a
lookup. Changed counts never matter, and removed hashes cost only a harmless false positive.

Measure that directly instead. On open, look up N random hashes in the pwnedcache and test each
against the filter. A Bloom filter has no false negatives, so every miss is a hash added after
the build, and the miss rate estimates the share of breached candidates that would be skipped.

- Sample with `WHERE hash >= ? ORDER BY hash LIMIT 1` and a random 20-byte key. SHA-1 values are
  spread evenly, so this should come close to a uniform sample, at one B-tree seek each.
- 10,000 samples should take around a second at most on a cold disk, and see about 10 misses at
  a 0.1% miss rate.
- Warn or refuse above a threshold such as 0.1%. Decide whether the time-based lag stays as a
  fallback.
- The header's `SourceSize` and `SourceMtime` can stay as they are, so there is no format bump
  and no forced rebuild.
- Comparing `COUNT(*)` with the build's `NumEntries` is no alternative: it scans all 56 GB.

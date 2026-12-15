# pwnedpasswords

Build breach-frequency password denylists from word lists.

A small security-research tool. It takes candidate passwords - either from word lists or by
brute-force generation - hashes each one with SHA-1, and looks the hash up in the read-only
`hashes` table of a sibling [pwnedcache](../pwnedcache/) database (an offline copy of the
[Have I Been Pwned password database](https://haveibeenpwned.com/Passwords)). Matches are
stored in `pwnedpasswords.db` by hash, and exported as plain-text or JSON denylists, ranked by
their current breach counts in the pwnedcache, for use during website account creation. The
whole table can also be dumped to CSV and reloaded with `merge`, which is how the database is
backed up or rebuilt under a new schema.

## Prerequisites

A `pwnedcache.db` built by the sibling `pwnedcache` tool. By default it is read from the
current directory; override with `--pwnedcache`.

For `bruteforce`, first build a membership filter (see below). Without it every candidate
hits the database, which is far too slow for brute-force search.

## Wordlists

https://github.com/danielmiessler/SecLists/tree/master/Passwords

## Usage

Read candidates from one or more word lists, one password per line, recording the passwords
found in the breach corpus. A file named `-` reads from stdin:

```
pwnedpasswords wordlist rockyou.txt other-list.txt
zcat rockyou.txt.gz | pwnedpasswords wordlist -
```

Build the membership filter once from the pwnedcache hashes. It is a split-block Bloom
filter, memory-mapped read-only at query time, that lets `bruteforce` skip all but a tiny
fraction of database lookups for candidates not in the corpus. Hashes added to the pwnedcache
after the build are missing from the filter, so their candidates are skipped. Commands warn once
`pwnedcache.db` was last changed 14 days or more after the build, and refuse a filter more than
60 days behind. Rebuild it after significant updates (it will not overwrite an existing filter,
so remove the old one first):

```
pwnedpasswords buildfilter --8GB              # 8 GiB filter (suggested) -> pwnedpasswords.filter
pwnedpasswords buildfilter --4GB              # smaller filter, higher false-positive rate
```

Generate candidates by brute force in odometer order, shortest first, recording matches as
it goes. It runs in parallel across all CPUs, checkpointing its position hourly and on
Ctrl-C to `$XDG_STATE_HOME/pwnedpasswords/resume.json` (falling back to `~/.local/state`).
A later `--resume` picks up from that checkpoint, restoring the alphabet, filter, worker
count, and progress settings the run used, so no arguments need to be repeated:

```
pwnedpasswords bruteforce --alphabet 1              # lowercase only
pwnedpasswords bruteforce --resume                  # continue the previous run
pwnedpasswords bruteforce --alphabet 1 --resume-from "dfxx"   # jump to a specific pattern
```

Export the most-breached passwords, ordered by breach count:

```
pwnedpasswords export --top 1000              # plain text, one password per line
pwnedpasswords export --top 1000 --format json
```

Dump the whole table as CSV, or merge one or more CSVs back in - skipping any password already
present. The CSV's count column is informational only: `merge` ignores it, as counts always come
from the pwnedcache. Together they back up the database and rebuild it under the current schema:
export from the old file, then merge into a fresh one.

```
pwnedpasswords -d old.db export --format csv > backup.csv
pwnedpasswords -d new.db merge backup.csv
```

`wordlist`, `bruteforce`, and `merge` are all additive: running them again accumulates matches.

## Flags

Persistent flags, valid on every command:

- `-d`, `--database` - output SQLite database (default `pwnedpasswords.db`)
- `-c`, `--pwnedcache` - read-only pwnedcache database (default `pwnedcache.db`)
- `-v`, `--verbose` - debug-level logging
- `--profile` - write a CPU profile of the run to `cpu.pprof`

`wordlist` flags:

- `--filter` - membership filter path (default `pwnedpasswords.filter`)
- `-p`, `--progress` - interval between progress reports (default 10s)

`buildfilter` flags. Exactly one of the three size flags is required; the probe count is
tuned per size for the lowest false-positive rate on the ~2 billion hash corpus:

- `--4GB` - 4 GiB filter, false positives ~1 in 1,350
- `--8GB` - 8 GiB filter (suggested), false positives ~1 in 240,000
- `--16GB` - 16 GiB filter, false positives ~1 in 130 million
- `--filter` - output filter path (default `pwnedpasswords.filter`)
- `-p`, `--progress` - interval between progress reports (default 10s)

`bruteforce` flags:

- `-a`, `--alphabet` - character set (required unless `--resume`):
  0 = digits, 1 = lowercase, 2 = +space +digits, 3 = +uppercase, 4 = +symbols
- `--resume` - continue the previous run from its saved checkpoint (mutually exclusive
  with `--alphabet` and `--resume-from`; explicit flags override the stored settings)
- `--resume-from` - resume from this pattern (as logged when interrupted)
- `--filter` - membership filter path (default `pwnedpasswords.filter`)
- `-w`, `--workers` - number of parallel workers (default: number of CPUs)
- `-p`, `--progress` - interval between progress reports (default 10s)
- `--checkpoint` - interval between resume-checkpoint writes (default 1h)

`export` flags:

- `-n`, `--top` - number of passwords to write (default 1000; `csv` dumps the whole table)
- `-f`, `--format` - output format, `text`, `json`, or `csv` (default `text`)
- `-p`, `--progress` - interval between progress reports (default 10s; `csv` only)

`merge` flags:

- `-p`, `--progress` - interval between progress reports (default 10s)


## Code layout

The tool is split into focused packages, all under `internal/`. The module root holds only
`main.go`, which hands the arguments and standard streams to `cli.Run`.

- `cli/` - the command line: a cobra builder per sub-command that parses flags, sets up
  the dual console-and-file logging, opens the databases and filter, and hands them to one
  of the library packages below, which do the real work.

- `checker/` - the shared core: hash a candidate, consult the filter, look any hit up in
  the `hashes` table, and record a match in the output database.
- `bruteforce/` - the parallel brute-force engine: odometer candidate enumeration, worker
  coordination, and chunk sizing.
- `wordlist/` - streams word-list files through the checker.
- `buildfilter/` - scans the pwnedcache hashes into the Bloom filter and writes it out.
- `export/` - writes denylists (text, JSON, CSV) and merges a CSV dump back in.
- `filter/` - the split-block Bloom filter: a `Builder` that fills it in memory and writes
  it out, and a `Filter` that memory-maps the file read-only for queries.
- `database/` - owns all the SQL: a read-only `Cache` handle on the pwnedcache hashes, and a
  `DB` handle on the output passwords with a batch writer for inserts. The
  sqlc-generated queries in `database/internal/sqlite/` can only be imported by `database`.
- `progress/` - running totals shared by the scanning commands, and the periodic
  progress/summary reporter.

## Bloom Filter

Database lookups are the bottleneck for bruteforce guessing, where the overwhelming
majority of candidates are misses. I have to use a database, as I can't fit the
full 50GB hash list in RAM, but we can vastly reduce the number of queries that
we pass on to the database using a Bloom Filter.

A bloom filter is a fascinating *probabilistic* data structure that trades huge
space savings for a lack of certainty. Its weakness is false-positives: it is
*always* correct when it says that a key is absent, but sometimes wrong when
it says the key is present.

The best part is that you can tune the filter to get more certainty by spending
more bytes. For this application we have built support for three different
filter sizes:

| size                | probes | false positives   |
|---------------------|--------|-------------------|
| `--4GB`             | 8      | ~1 in 1,350       |
| `--8GB` (suggested) | 16     | ~1 in 240,000     |
| `--16GB`            | 24     | ~1 in 130 million |

Choose a size that fits comfortably into your system's RAM, while leaving plenty
free to allow for file-system caching of the input and output database files.

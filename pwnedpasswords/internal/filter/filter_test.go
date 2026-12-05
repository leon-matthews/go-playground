package filter

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/bits"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeHashes returns n deterministic pseudo-random 20-byte hashes.
func makeHashes(n int) []SHA1Hash {
	r := rand.New(rand.NewSource(1))
	hashes := make([]SHA1Hash, n)
	for i := range hashes {
		r.Read(hashes[i][:])
	}
	return hashes
}

// writeFilter builds a filter over hashes and writes it beside a pretend source
// database, returning the paths of both.
func writeFilter(t *testing.T, numBlocks uint64, probes int, hashes []SHA1Hash) (path, source string) {
	t.Helper()
	dir := t.TempDir()
	source = filepath.Join(dir, "source.db")
	require.NoError(t, os.WriteFile(source, []byte("pretend database"), 0o644))
	path = filepath.Join(dir, "test.filter")

	built, err := New(numBlocks, probes)
	require.NoError(t, err)
	for _, h := range hashes {
		built.Add(h)
	}
	require.NoError(t, built.Write(path, source))
	return path, source
}

// editHeader rewrites the header of the filter file at path in place.
func editHeader(t *testing.T, path string, edit func(*header)) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	defer file.Close()

	buf := make([]byte, headerSize)
	_, err = io.ReadFull(file, buf)
	require.NoError(t, err)
	var h header
	_, err = binary.Decode(buf, binary.LittleEndian, &h)
	require.NoError(t, err)
	edit(&h)
	_, err = binary.Encode(buf, binary.LittleEndian, h)
	require.NoError(t, err)
	_, err = file.WriteAt(buf, 0)
	require.NoError(t, err)
}

func TestFilter(t *testing.T) {
	t.Run("BlocksForBytes finds the largest power of two that fits", func(t *testing.T) {
		assert.Equal(t, uint64(1), BlocksForBytes(0))
		assert.Equal(t, uint64(1), BlocksForBytes(bytesPerBlock))
		assert.Equal(t, uint64(2), BlocksForBytes(3*bytesPerBlock))
		// 16 GiB divides into exactly 2^28 blocks
		assert.Equal(t, uint64(1)<<28, BlocksForBytes(16<<30))
	})

	t.Run("New rejects non-power-of-two block counts", func(t *testing.T) {
		_, err := New(0, 8)
		require.Error(t, err)
		_, err = New(1000, 8)
		require.Error(t, err)

		f, err := New(1024, 8)
		require.NoError(t, err)
		assert.Equal(t, uint64(1024), f.NumBlocks)
	})

	t.Run("New rejects a block count too large to map", func(t *testing.T) {
		_, err := New(1<<57, 8)
		assert.ErrorContains(t, err, "at most")
	})

	t.Run("New rejects a probe count outside 1 to 64", func(t *testing.T) {
		_, err := New(1024, 0)
		require.Error(t, err)
		_, err = New(1024, maxProbes+1)
		require.Error(t, err)
	})

	t.Run("sets close to probes bits per element", func(t *testing.T) {
		// Multiply-shift probes can occasionally collide within a word, so an
		// element sets at most probes bits and, averaged out, only a hair under.
		for _, probes := range []int{8, 16, 24} {
			hashes := makeHashes(2000)
			total := 0
			for _, h := range hashes {
				f, err := New(8, probes)
				require.NoError(t, err)
				f.Add(h)
				set := 0
				for _, w := range f.words {
					set += bits.OnesCount64(w)
				}
				require.LessOrEqual(t, set, probes, "an element can set at most probes bits")
				total += set
			}
			mean := float64(total) / float64(len(hashes))
			assert.Greater(t, mean, float64(probes)-1.0, "collisions should be rare, keeping the mean near probes")
		}
	})

	t.Run("finds every added hash", func(t *testing.T) {
		f, err := New(4096, 16)
		require.NoError(t, err)
		hashes := makeHashes(2000)
		for _, h := range hashes {
			f.Add(h)
		}
		for _, h := range hashes {
			assert.True(t, f.contains(h), "added hash must be found")
		}
	})

	t.Run("never returns a false negative", func(t *testing.T) {
		f, err := New(1<<16, 24)
		require.NoError(t, err)
		hashes := makeHashes(50000)
		for _, h := range hashes {
			f.Add(h)
		}
		for _, h := range hashes {
			require.True(t, f.contains(h))
		}
	})

	t.Run("false-positive rate stays low at realistic load", func(t *testing.T) {
		// The suggested 8 GiB preset: about sixteen entries per block with sixteen
		// probes, where the sizing table predicts 1 in 175,000.
		const blocks = 1 << 14
		const load = 16
		f, err := New(blocks, 16)
		require.NoError(t, err)
		for _, h := range makeHashes(blocks * load) {
			f.Add(h)
		}

		// Draw fresh hashes that were not inserted
		r := rand.New(rand.NewSource(99))
		const trials = 1_000_000
		positives := 0
		var probe SHA1Hash
		for range trials {
			r.Read(probe[:])
			if f.contains(probe) {
				positives++
			}
		}
		rate := float64(positives) / trials
		assert.Less(t, rate, 2e-5, "false-positive rate must stay near the sizing table's 1 in 175,000")
	})

	t.Run("sorted hashes fill the blocks in ascending order", func(t *testing.T) {
		f, err := New(1024, 16)
		require.NoError(t, err)
		hashes := makeHashes(5000)
		slices.SortFunc(hashes, func(a, b SHA1Hash) int { return bytes.Compare(a[:], b[:]) })

		var previous uint64
		for _, h := range hashes {
			base, _ := locate(h, f.shift, f.probes)
			require.GreaterOrEqual(t, base, previous)
			previous = base
		}
		// The top bits are uniform, so the sweep reaches the last block
		assert.Equal(t, uint64(1023*wordsPerBlock), previous)
	})

	t.Run("a one-block filter puts every hash in that block", func(t *testing.T) {
		f, err := New(1, 8)
		require.NoError(t, err)
		for _, h := range makeHashes(100) {
			base, _ := locate(h, f.shift, f.probes)
			require.Zero(t, base)
			f.Add(h)
			require.True(t, f.contains(h))
		}
	})

	t.Run("survives a build, write, and reopen round trip", func(t *testing.T) {
		hashes := makeHashes(500)
		path, source := writeFilter(t, 2048, 16, hashes)

		loaded, err := Open(path, source)
		require.NoError(t, err)
		defer loaded.Close()

		assert.Equal(t, uint64(500), loaded.NumEntries)
		assert.Equal(t, uint64(2048), loaded.NumBlocks)
		assert.Equal(t, 16, loaded.probes)
		for _, h := range hashes {
			assert.True(t, loaded.Contains(h))
		}
	})

	t.Run("detects a changed source database", func(t *testing.T) {
		path, source := writeFilter(t, 1024, 8, makeHashes(1))

		// Rewriting the source changes its size and modification time
		require.NoError(t, os.WriteFile(source, []byte("changed content"), 0o644))

		_, err := Open(path, source)
		assert.ErrorIs(t, err, ErrStale)
	})

	t.Run("Open rejects a corrupt or outdated header", func(t *testing.T) {
		for _, test := range []struct {
			name string
			edit func(*header)
			want string
		}{
			{"no probes", func(h *header) { h.Probes = 0 }, "probes must be"},
			{"too many probes", func(h *header) { h.Probes = maxProbes + 1 }, "probes must be"},
			{"block count not a power of two", func(h *header) { h.NumBlocks = 3 }, "power of two"},
			{"block count too large to map", func(h *header) { h.NumBlocks = 1 << 60 }, "at most"},
			{"older version", func(h *header) { h.Version = 3 }, "unsupported filter version 3"},
		} {
			t.Run(test.name, func(t *testing.T) {
				path, source := writeFilter(t, 1024, 8, makeHashes(10))
				editHeader(t, path, test.edit)
				_, err := Open(path, source)
				assert.ErrorContains(t, err, test.want)
			})
		}
	})

	t.Run("Close unmaps the filter, and closing again is harmless", func(t *testing.T) {
		hashes := makeHashes(10)
		path, source := writeFilter(t, 1024, 8, hashes)
		loaded, err := Open(path, source)
		require.NoError(t, err)

		require.NoError(t, loaded.Close())
		assert.NoError(t, loaded.Close())
		// A query after Close panics in Go, rather than faulting on the unmapped memory
		assert.Panics(t, func() { loaded.Contains(hashes[0]) })
	})
}

// BenchmarkContains measures Contains throughput against the real, resident
// on-disk filter, isolating the filter's per-query cost from the import
// pipeline's database work. Override the defaults with FILTER_PATH and
// FILTER_SOURCE; the benchmark skips when the files are absent or stale.
func BenchmarkContains(b *testing.B) {
	path := envOr("FILTER_PATH", "../../pwnedpasswords.filter")
	source := envOr("FILTER_SOURCE", "../../pwnedcache.db")

	f, err := Open(path, source)
	if err != nil {
		b.Skipf("real filter unavailable: %v", err)
	}
	defer f.Close()

	// A million distinct random hashes probe a million random blocks across the
	// 16 GiB mapping. They almost all miss, but hit and miss touch the same one
	// cache line, so this still measures the dominant cost: the random fetch.
	const pool = 1 << 20
	hashes := makeHashes(pool)

	// Warm the mapping: a freshly mmap'd region has no page-table entries even
	// when the file is fully cached, so the first touch of each page is a minor
	// fault. Fault them all in now so the timed loops measure query cost, not
	// one-off faults.
	var warm bool
	for _, h := range hashes {
		warm = f.Contains(h)
	}
	runtime.KeepAlive(warm)

	b.Run("serial", func(b *testing.B) {
		i := 0
		for b.Loop() {
			f.Contains(hashes[i&(pool-1)])
			i++
		}
	})

	b.Run("parallel", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			var sink bool
			for pb.Next() {
				sink = f.Contains(hashes[i&(pool-1)])
				i++
			}
			runtime.KeepAlive(sink)
		})
	})
}

// envOr returns the environment variable named key, or fallback when it is unset.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

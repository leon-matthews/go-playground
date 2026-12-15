package cli

import (
	"bytes"
	"context"
	"crypto/sha1"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"local.dev/pwnedpasswords/internal/filter"
)

// Default paths, relative to the working folder each test moves into
const (
	cachePath  = "pwnedcache.db"
	filterPath = "pwnedpasswords.filter"
)

// writeCache builds a pwnedcache database holding each password's hash and count.
func writeCache(t *testing.T, counts map[string]int64) {
	t.Helper()
	ctx := context.Background()

	// Built by hand, as this tool never creates a pwnedcache database itself
	db, err := sql.Open("sqlite", cachePath)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, "CREATE TABLE hashes (hash BLOB PRIMARY KEY, count INTEGER NOT NULL) WITHOUT ROWID")
	require.NoError(t, err)
	for password, count := range counts {
		hash := sha1.Sum([]byte(password))
		_, err = db.ExecContext(ctx, "INSERT INTO hashes (hash, count) VALUES (?, ?)", hash[:], count)
		require.NoError(t, err)
	}
}

// writeFilter builds a membership filter over the passwords, fingerprinting the cache.
func writeFilter(t *testing.T, passwords ...string) {
	t.Helper()
	built, err := filter.New(64, 8)
	require.NoError(t, err)
	for _, password := range passwords {
		built.Add(sha1.Sum([]byte(password)))
	}
	require.NoError(t, built.Write(filterPath, cachePath))
}

func TestRun(t *testing.T) {
	// run executes one command line, returning its exit code and output streams
	run := func(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
		t.Helper()
		var out, errs bytes.Buffer
		code = Run(context.Background(), args, strings.NewReader(stdin), &out, &errs)
		return code, out.String(), errs.String()
	}

	t.Run("no arguments prints help", func(t *testing.T) {
		code, stdout, _ := run(t, "")
		assert.Equal(t, exitSuccess, code)
		assert.Contains(t, stdout, "Usage:")
	})

	t.Run("unknown flag fails", func(t *testing.T) {
		code, stdout, stderr := run(t, "", "--no-such-flag")
		assert.Equal(t, exitFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "unknown flag")
	})

	t.Run("merge from stdin, export to stdout", func(t *testing.T) {
		// Writing commands leave their run log in the working folder
		t.Chdir(t.TempDir())
		writeCache(t, map[string]int64{"hunter2": 65_763, "password123": 2_266_677})

		// The CSV's counts are ignored, and export reads the current ones from the cache
		code, _, stderr := run(t, "hunter2,1\npassword123,1\n", "merge", "-")
		require.Equal(t, exitSuccess, code, stderr)

		code, stdout, stderr := run(t, "", "export", "--top", "1")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Equal(t, "password123\n", stdout)

		code, stdout, stderr = run(t, "", "export", "--format", "csv")
		require.Equal(t, exitSuccess, code, stderr)
		assert.ElementsMatch(t, []string{"hunter2,65763", "password123,2266677"}, strings.Fields(stdout))
	})

	t.Run("export without a pwnedcache fails", func(t *testing.T) {
		t.Chdir(t.TempDir())
		code, _, stderr := run(t, "hunter2,65763\n", "merge", "-")
		require.Equal(t, exitSuccess, code, stderr)

		code, _, stderr = run(t, "", "export")
		assert.Equal(t, exitFailure, code)
		assert.Contains(t, stderr, cachePath)
	})

	// Two candidates, of which only one is in the breach corpus
	const wordlist = "hunter2\nnot-breached\n"

	t.Run("wordlist without a filter looks up every candidate", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeCache(t, map[string]int64{"hunter2": 65_763})

		code, _, stderr := run(t, wordlist, "wordlist", "-")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Contains(t, stderr, "no filter found")
		assert.Contains(t, stderr, "2 db reads")
		assert.Contains(t, stderr, "1 added")

		code, stdout, stderr := run(t, "", "export", "--format", "csv")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Equal(t, "hunter2,65763\n", stdout)
	})

	t.Run("wordlist with a filter looks up only its hits", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeCache(t, map[string]int64{"hunter2": 65_763})
		writeFilter(t, "hunter2")

		code, _, stderr := run(t, wordlist, "wordlist", "-")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Contains(t, stderr, "using filter")
		assert.NotContains(t, stderr, "behind the pwnedcache")
		assert.Contains(t, stderr, "1 db reads")

		code, stdout, stderr := run(t, "", "export", "--format", "csv")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Equal(t, "hunter2,65763\n", stdout)
	})

	// ageCache moves the pwnedcache's modification time forward by days
	ageCache := func(t *testing.T, days int) {
		t.Helper()
		info, err := os.Stat(cachePath)
		require.NoError(t, err)
		later := info.ModTime().Add(time.Duration(days) * 24 * time.Hour)
		require.NoError(t, os.Chtimes(cachePath, later, later))
	}

	t.Run("wordlist warns about a lagging filter", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeCache(t, map[string]int64{"hunter2": 65_763})
		writeFilter(t, "hunter2")
		ageCache(t, 15)

		code, _, stderr := run(t, wordlist, "wordlist", "-")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Contains(t, stderr, "filter is behind the pwnedcache")
		assert.Contains(t, stderr, "using filter")
	})

	t.Run("wordlist refuses a long-lagging filter", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeCache(t, map[string]int64{"hunter2": 65_763})
		writeFilter(t, "hunter2")
		ageCache(t, 61)

		code, _, stderr := run(t, wordlist, "wordlist", "-")
		assert.Equal(t, exitFailure, code)
		assert.Contains(t, stderr, "61 days behind")
	})

	t.Run("wordlist without a pwnedcache fails", func(t *testing.T) {
		t.Chdir(t.TempDir())
		code, _, stderr := run(t, wordlist, "wordlist", "-")
		assert.Equal(t, exitFailure, code)
		assert.Contains(t, stderr, cachePath)
	})
}

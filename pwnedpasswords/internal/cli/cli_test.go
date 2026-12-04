package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

		code, _, stderr := run(t, "hunter2,65763\npassword123,2266677\n", "merge", "-")
		require.Equal(t, exitSuccess, code, stderr)

		code, stdout, stderr := run(t, "", "export", "--top", "1")
		require.Equal(t, exitSuccess, code, stderr)
		assert.Equal(t, "password123\n", stdout)
	})
}

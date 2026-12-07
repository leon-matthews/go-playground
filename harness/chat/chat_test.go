package chat_test

import (
	"testing"

	"github.com/alecthomas/assert/v2"

	"local.dev/harness/chat"
)

func TestNew(t *testing.T) {
	t.Run("accepts valid base URL", func(t *testing.T) {
		_, err := chat.New("http://localhost:1234/", "supadupa3")
		assert.NoError(t, err)
	})

	t.Run("rejects empty base URL", func(t *testing.T) {
		_, err := chat.New("", "supadupa3")
		assert.EqualError(t, err, `invalid base URL: ""`)
	})

	t.Run("rejects schemaless base URL", func(t *testing.T) {
		_, err := chat.New("localhost", "supadupa3")
		assert.EqualError(t, err, `invalid base URL: ""`)
	})
}

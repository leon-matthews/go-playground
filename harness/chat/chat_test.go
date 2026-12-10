package chat_test

import (
	"testing"

	"github.com/alecthomas/assert/v2"

	"local.dev/harness/chat"
)

func TestNew(t *testing.T) {
	const modelName = "supadupa3"

	t.Run("accepts valid base URL", func(t *testing.T) {
		_, err := chat.New("http://localhost:1234/", modelName)
		assert.NoError(t, err)
	})

	t.Run("rejects empty base URL", func(t *testing.T) {
		_, err := chat.New("", modelName)
		assert.EqualError(t, err, `invalid base URL: ""`)
	})

	t.Run("rejects schemaless base URL", func(t *testing.T) {
		_, err := chat.New("localhost", modelName)
		assert.EqualError(t, err, `invalid base URL: "localhost"`)
	})
}

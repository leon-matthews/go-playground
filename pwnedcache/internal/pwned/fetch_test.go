package pwned

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// roundTripFunc lets a plain function stand in for the network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFetchConditional(t *testing.T) {
	const body = "003D68EB55068C33ACE09247EE4C639306B:3\r\n"

	// fetch makes one Fetch with etag, returning the request sent and the response
	fetch := func(t *testing.T, etag string, status int) (*http.Request, *HashResponse) {
		t.Helper()
		var sent *http.Request
		client := NewClient()
		client.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sent = r
			return &http.Response{
				StatusCode: status,
				Header:     http.Header{"Etag": {`"fresh"`}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    r,
			}, nil
		})
		resp, err := client.Fetch(context.Background(), "cafe5", etag, new(bytes.Buffer))
		require.NoError(t, err)
		require.NotNil(t, sent)
		return sent, resp
	}

	t.Run("first fetch sends no If-None-Match", func(t *testing.T) {
		sent, resp := fetch(t, "", http.StatusOK)
		_, present := sent.Header["If-None-Match"]
		assert.False(t, present)
		assert.True(t, resp.Changed)
		assert.Equal(t, `"fresh"`, resp.Etag)
		assert.Equal(t, body, string(resp.Hashes))
	})

	t.Run("repeat fetch sends the stored ETag", func(t *testing.T) {
		sent, resp := fetch(t, `"stored"`, http.StatusNotModified)
		assert.Equal(t, `"stored"`, sent.Header.Get("If-None-Match"))
		assert.False(t, resp.Changed)
		assert.Equal(t, `"stored"`, resp.Etag)
		assert.Empty(t, resp.Hashes)
	})
}

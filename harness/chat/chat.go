package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
)

// Message is a single entry in a conversation, in an OpenAI-compatible format.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequest encodes an OpenAI-compatible JSON request
type chatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
}

// chatResponse decodes an OpenAI-compatible JSON response
type chatResponse struct {
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
}

type client struct {
	baseURL *url.URL
	client  *http.Client
	model   string
}

// New attempts to creates a chat client
func New(baseURL, model string) (*client, error) {
	// Validate baseURL
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parsing URL: %w", err)
	}
	log.Println(u.Scheme)
	log.Println(u.Host)
	log.Println(u.Hostname())
	if u.Scheme == "" {
		u.Scheme = "https"
	}

	if u.Hostname() == "" {
		return nil, fmt.Errorf("invalid base URL: %q", u.String())
	}

	c := client{
		baseURL: u,
		client:  &http.Client{},
		model:   model,
	}
	return &c, nil
}

// Chat returns the first choice from the model's response
func (c *client) Chat(ctx context.Context, messages []Message) (Message, error) {
	// Build JSON request
	body, err := json.Marshal(chatRequest{
		Model:    c.model,
		Messages: messages,
	})
	if err != nil {
		return Message{}, fmt.Errorf("encoding chat request: %w", err)
	}

	// Send request
	endPoint := c.baseURL.JoinPath("chat/completions").String()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endPoint, bytes.NewReader(body))
	if err != nil {
		return Message{}, fmt.Errorf("building chat request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("making chat request: %w", err)
	}
	defer resp.Body.Close()

	// Read response, return first choice
	if resp.StatusCode != http.StatusOK {
		return Message{}, fmt.Errorf("chat server returned %s", resp.Status)
	}
	var out chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Message{}, fmt.Errorf("decoding chat response: %w", err)
	}
	if len(out.Choices) == 0 {
		return Message{}, fmt.Errorf("chat server returned no choices")
	}
	return out.Choices[0].Message, nil
}

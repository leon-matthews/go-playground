package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
)

const (
	defaultModel   = "gemma4:e4b"
	defaultBaseURL = "http://localhost:11434/v1"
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

func NewClient() (*client, error) {
	rawURL := env("HARNESS_BASE_URL", defaultBaseURL)
	baseURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid base url: %w", err)
	}
	if baseURL.Scheme == "" {
		return nil, fmt.Errorf("invalid base URL: %s", rawURL)
	}

	model := env("HARNESS_MODEL", defaultModel)

	c := client{
		baseURL: baseURL,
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

// env reads an environment variable, falling back to a default.
func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

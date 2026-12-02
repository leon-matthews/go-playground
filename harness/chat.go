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

// chatResponse encodes an OpenAI-compatible JSON request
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

// env reads an environment variable, falling back to a default.
func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// chat returns the first choice from the model's reponse
func chat(ctx context.Context, messages []Message) (Message, error) {
	// Build JSON request
	body, err := json.Marshal(chatRequest{
		Model:    env("HARNESS_MODEL", defaultModel),
		Messages: messages,
	})
	if err != nil {
		return Message{}, err
	}

	// Send request
	baseURL := env("HARNESS_BASE_URL", defaultBaseURL)
	endpoint, err := url.JoinPath(baseURL, "chat/completions")
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()

	// Read response, return first choice
	if resp.StatusCode != http.StatusOK {
		return Message{}, fmt.Errorf("model server returned %s", resp.Status)
	}
	var out chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Message{}, err
	}
	if len(out.Choices) == 0 {
		return Message{}, fmt.Errorf("model returned no choices")
	}
	return out.Choices[0].Message, nil
}

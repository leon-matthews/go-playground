// Package main implements a bare-bones agent harness
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"local.dev/harness/chat"
)

const (
	defaultModel   = "gemma4:e4b"
	defaultBaseURL = "http://localhost:9931/v1"
)

func main() {
	// Exit on ctrl+c or a polite kill request
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	err := run(ctx, os.Args[1:], os.Stdout)
	switch {
	case err == nil:
		return
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "interrupted")
		os.Exit(128 + int(syscall.SIGINT)) // Also SIGTERM, but who's counting?
	default:
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// env reads an environment variable, falling back to a default.
func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	baseURL := env("HARNESS_BASE_URL", defaultBaseURL)
	model := env("HARNESS_MODEL", defaultModel)

	client, err := chat.New(baseURL, model)
	if err != nil {
		return err
	}

	prompt := strings.Join(args, " ")
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		prompt = "Please output a greeting using a prime number of words"
	}
	messages := []chat.Message{
		{Role: "user", Content: prompt},
	}

	reply, err := client.Chat(ctx, messages)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, reply.Content)
	return nil
}

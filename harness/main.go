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
)

func main() {
	// Exit on ctrl+c or a polite kill request
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	switch {
	case err == nil:
		return
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "interrupted")
		os.Exit(130) // 128 + signal number
	default:
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	prompt := strings.Join(args, " ")
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		prompt = "How many cities does New Zealand have?"
	}

	messages := []Message{
		{Role: "user", Content: prompt},
	}
	reply, err := chat(ctx, messages)
	if err != nil {
		return err
	}
	fmt.Println(reply.Content)
	return nil
}

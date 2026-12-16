package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"local.dev/shift"
)

func main() {
	// Flags from user
	key := flag.Int("key", 1, "shift value")
	flag.Parse()

	// Input from stdin
	ciphertext, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Encrypt and output
	plaintext := shift.Decipher(byte(*key), ciphertext)
	os.Stdout.Write(plaintext)
}

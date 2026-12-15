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
	plaintext, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Encrypt and output
	ciphertext := shift.Encipher(byte(*key), plaintext)
	os.Stdout.Write(ciphertext)
}

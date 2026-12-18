package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"

	"local.dev/shift"
)

func main() {
	// Flags from user
	keyHex := flag.String("key", "01", "key in hexadecimal (eg. 'ff')")
	flag.Parse()

	key, err := hex.DecodeString(*keyHex)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Input from stdin
	plaintext, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Encrypt and output
	ciphertext := shift.Encipher(key, plaintext)
	os.Stdout.Write(ciphertext)
}

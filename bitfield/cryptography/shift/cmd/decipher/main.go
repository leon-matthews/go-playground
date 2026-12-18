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
	ciphertext, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Encrypt and output
	plaintext := shift.Decipher(key, ciphertext)
	os.Stdout.Write(plaintext)
}

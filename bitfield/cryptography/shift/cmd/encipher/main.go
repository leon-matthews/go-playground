package main

import (
	"fmt"
	"io"
	"os"

	"local.dev/shift"
)

func main() {
	plaintext, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	ciphertext := shift.Encipher(1, plaintext)
	os.Stdout.Write(ciphertext)
}

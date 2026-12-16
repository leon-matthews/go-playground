package shift

import (
	"bytes"
	"fmt"
)

func Decipher(key byte, ciphertext []byte) []byte {
	return Encipher(-key, ciphertext)
}

// Crack attempts to find the key that deciphers to plaintext starting with crib
func Crack(ciphertext, crib []byte) (byte, error) {
	var key byte = 0
	for key := range 256 {
		plaintext := Decipher(byte(key), ciphertext[:len(crib)])
		if bytes.HasPrefix(plaintext, crib) {
			return byte(key), nil
		}
	}
	return key, fmt.Errorf("cracking %s using crib %s", ciphertext, crib)
}

// Encipher performs a byte-level Caesar-shift encryption
func Encipher(key byte, plaintext []byte) []byte {
	ciphertext := make([]byte, len(plaintext))
	for i, b := range plaintext {
		ciphertext[i] = b + key
	}
	return ciphertext
}

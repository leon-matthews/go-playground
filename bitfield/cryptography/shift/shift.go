package shift

func Decipher(key byte, ciphertext []byte) []byte {
	return Encipher(-key, ciphertext)
}

// Encipher performs a byte-level Caesar-shift encryption
func Encipher(key byte, plaintext []byte) []byte {
	ciphertext := make([]byte, len(plaintext))
	for i, b := range plaintext {
		ciphertext[i] = b + key
	}
	return ciphertext
}

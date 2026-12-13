package shift

// Encipher performs a byte-level Caesar-shift encryption
func Encipher(key byte, plaintext []byte) []byte {
	ciphertext := make([]byte, len(plaintext))
	for i, b := range plaintext {
		ciphertext[i] = b + key
	}
	return ciphertext
}

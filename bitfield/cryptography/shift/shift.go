package shift

func Decipher(key []byte, ciphertext []byte) []byte {
	plaintext := make([]byte, len(ciphertext))
	for i, b := range ciphertext {
		plaintext[i] = b - key[i%len(key)]
	}
	return plaintext
}

// Crack attempts to find the key that deciphers to plaintext starting with crib
func Crack(ciphertext, crib []byte) ([]byte, error) {
	// var key []byte
	// for key := range 256 {
	// 	plaintext := Decipher(key), ciphertext[:len(crib)])
	// 	if bytes.HasPrefix(plaintext, crib) {
	// 		return byte(key), nil
	// 	}
	// }
	// return key, fmt.Errorf("cracking %s using crib %s", ciphertext, crib)
	return nil, nil
}

// Encipher performs a byte-level Caesar-shift encryption
func Encipher(key []byte, plaintext []byte) []byte {
	ciphertext := make([]byte, len(plaintext))
	for i, b := range plaintext {
		ciphertext[i] = b + key[i%len(key)]
	}
	return ciphertext
}

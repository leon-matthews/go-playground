package main

func main() {
	// // Flags from user
	// crib := flag.String("crib", "", "plaintext starts with this")
	// flag.Parse()
	//
	//	if *crib == "" {
	//		fmt.Fprintln(os.Stderr, "Please specify a crib text with -crib")
	//		os.Exit(1)
	//	}
	//
	// // Input from stdin
	// ciphertext, err := io.ReadAll(os.Stdin)
	//
	//	if err != nil {
	//		fmt.Fprintln(os.Stderr, err)
	//		os.Exit(1)
	//	}
	//
	// // Encrypt and output
	// key, err := shift.Crack(ciphertext, []byte(*crib))
	//
	//	if err != nil {
	//		fmt.Fprintln(os.Stderr, err)
	//		os.Exit(1)
	//	}
	//
	// plaintext := shift.Decipher(key, ciphertext)
	// os.Stdout.Write(plaintext)
}

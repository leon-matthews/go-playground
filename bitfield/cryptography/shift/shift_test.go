package shift_test

import (
	"fmt"
	"testing"

	"github.com/alecthomas/assert/v2"

	"local.dev/shift"
)

var cases = []struct {
	key                   []byte
	plaintext, ciphertext []byte
}{
	{
		key:        []byte{1},
		plaintext:  []byte("HAL"),
		ciphertext: []byte("IBM"),
	},
	{
		key:        []byte{1, 2, 3},
		plaintext:  []byte{0, 0, 0},
		ciphertext: []byte{1, 2, 3},
	},
	{
		key:        []byte{1, 2},
		plaintext:  []byte{0, 1, 2, 3},
		ciphertext: []byte{1, 3, 3, 5},
	},
	// {
	// 	key:        2,
	// 	plaintext:  []byte("SPEC"),
	// 	ciphertext: []byte("URGE"),
	// },
	// {
	// 	key:        3,
	// 	plaintext:  []byte("PERK"),
	// 	ciphertext: []byte("SHUN"),
	// },
	// {
	// 	key:        4,
	// 	plaintext:  []byte("GEL"),
	// 	ciphertext: []byte("KIP"),
	// },
	// {
	// 	key:        7,
	// 	plaintext:  []byte("CHEER"),
	// 	ciphertext: []byte("JOLLY"),
	// },
	// {
	// 	key:        10,
	// 	plaintext:  []byte("BEEF"),
	// 	ciphertext: []byte("LOOP"),
	// },
}

func TestEncipher(t *testing.T) {
	t.Parallel()

	for _, tt := range cases {
		name := fmt.Sprintf("encipher %s to %s", tt.plaintext, tt.ciphertext)
		t.Run(name, func(t *testing.T) {
			got := shift.Encipher(tt.key, tt.plaintext)
			assert.Equal(t, tt.ciphertext, got)
		})
	}
}

func TestDecipher(t *testing.T) {
	t.Parallel()

	for _, tt := range cases {
		name := fmt.Sprintf("decipher %s to %s", tt.ciphertext, tt.plaintext)
		t.Run(name, func(t *testing.T) {
			got := shift.Decipher(tt.key, tt.ciphertext)
			assert.Equal(t, tt.plaintext, got)
		})
	}
}

func TestCrack(t *testing.T) {
	t.Parallel()

	//	t.Run("finds keys", func(t *testing.T) {
	//		for _, tt := range cases {
	//			crib := tt.plaintext[:3]
	//			name := fmt.Sprintf("crack %s using crib %s", tt.ciphertext, crib)
	//			t.Run(name, func(t *testing.T) {
	//				got, err := shift.Crack(tt.ciphertext, crib)
	//				assert.NoError(t, err)
	//				assert.Equal(t, tt.key, got)
	//			})
	//		}
	//	})
	//
	//	t.Run("returns error when no key found", func(t *testing.T) {
	//		_, err := shift.Crack([]byte("impossible"), []byte("bogus"))
	//		assert.Error(t, err)
	//	})
}

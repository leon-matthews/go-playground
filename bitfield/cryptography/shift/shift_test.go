package shift_test

import (
	"fmt"
	"testing"

	"github.com/alecthomas/assert/v2"

	"local.dev/shift"
)

func TestEncipher(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input, want []byte
	}{
		{[]byte("HAL"), []byte("IBM")},
		{[]byte("ADD"), []byte("BEE")},
		{[]byte("ANA"), []byte("BOB")},
		{[]byte("INKS"), []byte("JOLT")},
		{[]byte("STAR"), []byte("TUBS")},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("transform %s to %s", tt.input, tt.want)
		t.Run(name, func(t *testing.T) {
			got := shift.Encipher(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

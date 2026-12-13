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
		key         byte
		input, want []byte
	}{
		{1, []byte("HAL"), []byte("IBM")},
		{2, []byte("SPEC"), []byte("URGE")},
		{3, []byte("PERK"), []byte("SHUN")},
		{4, []byte("GEL"), []byte("KIP")},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("transform %s to %s", tt.input, tt.want)
		t.Run(name, func(t *testing.T) {
			got := shift.Encipher(tt.key, tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

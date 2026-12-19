package parser

import (
	"errors"
	"math"
	"testing"
)

func TestSourceByteRangeCapacity(t *testing.T) {
	// Test the native byte-count boundary without allocating a 4 GiB string.
	for _, size := range []uint64{0, math.MaxUint32 - 1, math.MaxUint32} {
		if err := checkSourceSize(size); err != nil {
			t.Fatalf("%d: %v", size, err)
		}
	}
	for _, size := range []uint64{math.MaxUint32 + 1, math.MaxUint64} {
		if err := checkSourceSize(size); !errors.Is(err, ErrSourceTooLarge) {
			t.Fatalf("%d: %v", size, err)
		}
	}
}

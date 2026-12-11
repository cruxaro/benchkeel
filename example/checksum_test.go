package example

import (
	"crypto/sha256"
	"os"
	"testing"
)

var result [32]byte

// BenchmarkChecksum is a real benchmark with an explicitly optional injected
// regression. Keep both variants on the same machine and work profile.
func BenchmarkChecksum(b *testing.B) {
	data := make([]byte, 512)
	for i := range data {
		data[i] = byte(i)
	}
	extra := os.Getenv("BENCHKEEL_VARIANT") == "slow"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h := sha256.Sum256(data)
		for n := 0; n < 3; n++ {
			h = sha256.Sum256(h[:])
		}
		if extra {
			h = additionalRounds(h)
		}
		result = h
	}
}

//go:noinline
func additionalRounds(value [32]byte) [32]byte {
	for round := 0; round < 23; round++ {
		value = sha256.Sum256(value[:])
	}
	return value
}

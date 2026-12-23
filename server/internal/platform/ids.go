package platform

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// NewUUID makes a random id (version 4).
func NewUUID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails: Go stops the program instead
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// RandomBelow gives an unpredictable number from 0 to n-1.
func RandomBelow(n int) int {
	v, _ := rand.Int(rand.Reader, big.NewInt(int64(n)))
	return int(v.Int64())
}

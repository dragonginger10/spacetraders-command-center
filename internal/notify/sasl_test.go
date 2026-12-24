package notify

import (
	"crypto/sha1" //nolint:gosec // the RFC 5802 example uses it
	"crypto/sha256"
	"hash"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The example exchanges of RFC 5802 and RFC 7677.
func TestSCRAMExamples(t *testing.T) {
	for _, c := range []struct {
		hash                             func() hash.Hash
		nonce, serverFirst, final, proof string
	}{
		{sha1.New, "fyko+d2lbbFgONRv9qkxdawL",
			"r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,s=QSXCR+Q6sek8bf92,i=4096",
			"c=biws,r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,p=v0X8v3Bz2T0CJGbJQyF0X+HI4Ts=",
			"v=rmF9pqV8S7suAoZWja4dJRkFsKQ="},
		{sha256.New, "rOprNGfwEbeRWgbNEkqO",
			"r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096",
			"c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ=",
			"v=6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4="},
	} {
		s := newSCRAM(c.hash, "user", "pencil", c.nonce)
		assert.Equal(t, "n=user,r="+c.nonce, s.first())
		final, err := s.final(c.serverFirst)
		require.NoError(t, err)
		assert.Equal(t, c.final, final)
		assert.NoError(t, s.verify(c.proof))
		assert.Error(t, s.verify("v=AAAA"))
	}
}

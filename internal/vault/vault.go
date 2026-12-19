// Package vault encrypts small secrets (API tokens) at rest with AES-256-GCM.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const keySize = 32

var (
	// ErrKeyUnreadable means the key file exists but cannot be used: it could
	// not be read or is not exactly 32 bytes. The file is never modified.
	ErrKeyUnreadable = errors.New("vault: key file unreadable")
	// ErrDecrypt means sealed data failed authentication or is malformed.
	ErrDecrypt = errors.New("vault: decryption failed")
)

// Vault seals and opens data with a single AES-256-GCM key.
type Vault struct {
	aead cipher.AEAD
}

// LoadOrCreate loads the key at path. If the file does not exist, it creates
// the parent directory (0700) and a random 32-byte key (0600). An existing
// file is never created over, truncated or rewritten.
func LoadOrCreate(path string) (*Vault, error) {
	key, err := readKey(path)
	if errors.Is(err, os.ErrNotExist) {
		key, err = createKey(path)
	}
	if err != nil {
		return nil, err
	}
	return newVault(key)
}

func readKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path) //nolint:gosec // path is operator-configured
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrKeyUnreadable, err)
	}
	if len(key) != keySize {
		return nil, fmt.Errorf("%w: expected %d bytes, found %d", ErrKeyUnreadable, keySize, len(key))
	}
	return key, nil
}

func createKey(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("vault: create key dir: %w", err)
	}
	key := make([]byte, keySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("vault: generate key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path is operator-configured
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			// Lost a creation race; use whatever the winner wrote.
			return readKey(path)
		}
		return nil, fmt.Errorf("vault: create key file: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		_ = f.Close()
		_ = os.Remove(path) // we created it a moment ago; don't leave a partial key
		return nil, fmt.Errorf("vault: write key file: %w", err)
	}
	// Flush to disk before tokens are sealed with this key: a crash must not
	// leave sealed tokens behind an empty key file.
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("vault: sync key file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("vault: close key file: %w", err)
	}
	return key, nil
}

func newVault(key []byte) (*Vault, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("vault: gcm: %w", err)
	}
	return &Vault{aead: aead}, nil
}

// Seal encrypts plaintext. The output is nonce || ciphertext.
func (v *Vault) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("vault: nonce: %w", err)
	}
	return v.aead.Seal(nonce, nonce, plaintext, nil), nil
}

// Open decrypts the output of Seal. It returns ErrDecrypt if the data is
// malformed, tampered with, or sealed under a different key.
func (v *Vault) Open(sealed []byte) ([]byte, error) {
	n := v.aead.NonceSize()
	if len(sealed) < n+v.aead.Overhead() {
		return nil, ErrDecrypt
	}
	plain, err := v.aead.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plain, nil
}

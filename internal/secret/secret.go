// Package secret keeps the master key used to encrypt credentials at rest.
// The key is either supplied as base64 in TODO_MASTER_KEY or generated once
// and stored in ${TODO_DATA_DIR}/secret.key with mode 0600.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// KeyBytes is the required master key size (AES-256).
	KeyBytes = 32
	// FileName is the master key file inside the data directory.
	FileName = "secret.key"

	version     = 1
	nonceBytes  = 12
	aadLLMKey   = "todo.llm.api_key.v1"
	keyFileMode = 0o600
)

// Keyring encrypts small secrets with AES-256-GCM.
type Keyring struct {
	aead cipher.AEAD
}

// Path returns the master key file path for a data directory.
func Path(dataDir string) string { return filepath.Join(dataDir, FileName) }

// LoadOrCreate loads the master key from encoded (base64) when provided,
// otherwise from the key file, generating and persisting a new key on first
// start. It never prints or returns the key material.
func LoadOrCreate(dataDir, encoded string) (*Keyring, error) {
	if strings.TrimSpace(encoded) != "" {
		key, err := decodeKey(encoded)
		if err != nil {
			return nil, fmt.Errorf("TODO_MASTER_KEY: %w", err)
		}
		return New(key)
	}

	path := Path(dataDir)
	body, err := os.ReadFile(path)
	switch {
	case err == nil:
		// The key is raw binary and may itself end in a whitespace byte; only
		// strip the specific trailing newline an editor may have added.
		key := body
		switch {
		case len(key) == KeyBytes+1 && key[KeyBytes] == '\n':
			key = key[:KeyBytes]
		case len(key) == KeyBytes+2 && key[KeyBytes] == '\r' && key[KeyBytes+1] == '\n':
			key = key[:KeyBytes]
		}
		if len(key) != KeyBytes {
			return nil, fmt.Errorf("master key file %s must contain exactly %d bytes", path, KeyBytes)
		}
		if err := ensurePrivate(path); err != nil {
			return nil, err
		}
		return New(key)
	case errors.Is(err, os.ErrNotExist):
		// Generate below.
	default:
		return nil, fmt.Errorf("read master key file: %w", err)
	}

	key := make([]byte, KeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := writeFileAtomic(dataDir, path, key); err != nil {
		return nil, fmt.Errorf("write master key file: %w", err)
	}
	return New(key)
}

// New builds a Keyring from a raw 32-byte key.
func New(key []byte) (*Keyring, error) {
	if len(key) != KeyBytes {
		return nil, fmt.Errorf("master key must be %d bytes", KeyBytes)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	return &Keyring{aead: aead}, nil
}

// Encrypt seals plaintext with a random nonce. The output is
// version || nonce || ciphertext.
func (k *Keyring) Encrypt(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, nonceBytes)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	out := make([]byte, 1+nonceBytes, 1+nonceBytes+len(plaintext)+k.aead.Overhead())
	out[0] = version
	copy(out[1:], nonce)
	out = k.aead.Seal(out, nonce, plaintext, []byte(aadLLMKey))
	return out, nil
}

// Decrypt opens a blob produced by Encrypt.
func (k *Keyring) Decrypt(blob []byte) ([]byte, error) {
	if len(blob) < 1+nonceBytes+k.aead.Overhead() {
		return nil, errors.New("encrypted value is too short")
	}
	if blob[0] != version {
		return nil, fmt.Errorf("unsupported encrypted value version %d", blob[0])
	}
	nonce := blob[1 : 1+nonceBytes]
	plaintext, err := k.aead.Open(nil, nonce, blob[1+nonceBytes:], []byte(aadLLMKey))
	if err != nil {
		return nil, errors.New("decrypt failed: wrong master key or corrupted data")
	}
	return plaintext, nil
}

func decodeKey(encoded string) ([]byte, error) {
	encoded = strings.TrimSpace(encoded)
	var lastErr error
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		key, err := enc.DecodeString(encoded)
		if err != nil {
			lastErr = err
			continue
		}
		if len(key) != KeyBytes {
			return nil, fmt.Errorf("decoded key is %d bytes, want %d", len(key), KeyBytes)
		}
		return key, nil
	}
	return nil, fmt.Errorf("invalid base64: %v", lastErr)
}

// ensurePrivate tightens an existing master-key file that was copied or edited
// with group/world permissions.
func ensurePrivate(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat master key file: %w", err)
	}
	if info.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := os.Chmod(path, keyFileMode); err != nil {
		return fmt.Errorf("tighten master key file permissions: %w", err)
	}
	return nil
}

func writeFileAtomic(dir, path string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".secret-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(keyFileMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

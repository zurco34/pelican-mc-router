// Package credentials seals application credentials with deployment-mounted keys.
package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

var ErrUnavailable = errors.New("credential encryption is unavailable or credentials cannot be opened")

// Vault is immutable. The first key encrypts new credentials; subsequent keys
// allow a staged rotation while existing credentials still need to be opened.
type Vault struct {
	keys []key
}

type key struct {
	aead    cipher.AEAD
	signing [32]byte
}

func New(raw []byte) (*Vault, error) {
	lines := strings.Fields(string(raw))
	if len(lines) < 1 || len(lines) > 4 {
		return nil, ErrUnavailable
	}
	v := &Vault{}
	for _, line := range lines {
		decoded, err := base64.StdEncoding.Strict().DecodeString(line)
		if err != nil || len(decoded) != 32 {
			clear(decoded)
			return nil, ErrUnavailable
		}
		block, err := aes.NewCipher(decoded)
		if err != nil {
			clear(decoded)
			return nil, ErrUnavailable
		}
		mac := hmac.New(sha256.New, decoded)
		mac.Write([]byte("pelican-mc-router preview key v1"))
		var signing [32]byte
		mac.Sum(signing[:0])
		clear(decoded)
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, ErrUnavailable
		}
		v.keys = append(v.keys, key{aead: aead, signing: signing})
	}
	return v, nil
}

func (v *Vault) Seal(scope string, value []byte) (string, error) {
	if v == nil || len(value) == 0 || len(value) > 4096 {
		return "", ErrUnavailable
	}
	encrypted := v.keys[0].aead.Seal(nil, nil, value, []byte(scope))
	return "v1:" + base64.RawStdEncoding.EncodeToString(encrypted), nil
}

func (v *Vault) Open(scope, value string) ([]byte, error) {
	if v == nil || len(value) > 6000 {
		return nil, ErrUnavailable
	}
	encoded, ok := strings.CutPrefix(value, "v1:")
	if !ok {
		return nil, ErrUnavailable
	}
	encrypted, err := base64.RawStdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, ErrUnavailable
	}
	for _, k := range v.keys {
		cleartext, err := k.aead.Open(nil, nil, encrypted, []byte(scope))
		if err == nil {
			return cleartext, nil
		}
	}
	return nil, ErrUnavailable
}

func (v *Vault) PreviewBinding(value string) string {
	mac := hmac.New(sha256.New, v.keys[0].signing[:])
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

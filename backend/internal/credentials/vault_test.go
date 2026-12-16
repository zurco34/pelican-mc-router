package credentials

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"
)

func TestSealedCredentialScopeAndRotation(t *testing.T) {
	encode := func(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }
	old, err := New([]byte(encode(1)))
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := New([]byte(encode(2) + "\n" + encode(1)))
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("fixture-credential")
	first, err := old.Seal("panel-a", key)
	if err != nil {
		t.Fatal(err)
	}
	second, err := old.Seal("panel-a", key)
	if err != nil || first == second {
		t.Fatal("nonce was reused", err)
	}
	if bytes.Contains([]byte(first), key) {
		t.Fatal("credential exposed")
	}
	opened, err := rotated.Open("panel-a", first)
	if err != nil || !bytes.Equal(opened, key) {
		t.Fatal("old key could not be opened during rotation", err)
	}
	if _, err := rotated.Open("panel-b", first); !errors.Is(err, ErrUnavailable) {
		t.Fatal("credential was accepted for another scope", err)
	}
	if _, err := rotated.Open("panel-a", first[:len(first)-3]); !errors.Is(err, ErrUnavailable) {
		t.Fatal("modified ciphertext accepted", err)
	}
	rewrapped, err := rotated.Seal("panel-a", opened)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Open("panel-a", rewrapped); !errors.Is(err, ErrUnavailable) {
		t.Fatal("new credentials used old key", err)
	}
	clear(opened)
}

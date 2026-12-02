package secrets

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"
)

func TestSealOpens(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	box, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal([]byte("private key"), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("private key")) {
		t.Fatal("the sealed value carries the plain text")
	}
	again, _ := box.Seal([]byte("private key"), "example.com")
	if bytes.Equal(sealed, again) {
		t.Error("two seals of one value are equal: the nonce repeats")
	}
	if plain, err := box.Open(sealed, "example.com"); err != nil || string(plain) != "private key" {
		t.Fatalf("open %q %v", plain, err)
	}
	if _, err := box.Open(sealed, "example.org"); err == nil {
		t.Error("a value opened under another label")
	}
	other, _ := New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)))
	if _, err := other.Open(sealed, "example.com"); err == nil {
		t.Error("a value opened under another key")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := box.Open(sealed, "example.com"); err == nil {
		t.Error("a changed value opened")
	}
}

func TestKeyAndNoKey(t *testing.T) {
	for _, bad := range []string{"short", base64.StdEncoding.EncodeToString(make([]byte, 16)), "%%%"} {
		if _, err := New(bad); err == nil {
			t.Errorf("key %q accepted", bad)
		}
	}
	box, err := New("")
	if err != nil || box != nil {
		t.Fatalf("an empty key: %v %v", box, err)
	}
	if _, err := box.Seal([]byte("x"), "l"); !errors.Is(err, ErrNoKey) {
		t.Errorf("seal without a key: %v", err)
	}
}

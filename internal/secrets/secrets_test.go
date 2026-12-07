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

func key(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func TestARingOpensWhatItsOlderKeysSealed(t *testing.T) {
	old, err := New(key(7))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := old.Seal([]byte("dkim"), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := New(key(9) + "," + key(7))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := rotated.Open(sealed, "example.com"); err != nil || string(plain) != "dkim" {
		t.Fatalf("open under the previous key: %q %v", plain, err)
	}
	if rotated.Current(sealed) || !old.Current(sealed) {
		t.Fatal("Current does not tell the key that sealed the value")
	}
	again, err := rotated.Reseal(sealed, "example.com")
	if err != nil || !rotated.Current(again) {
		t.Fatalf("reseal: %v", err)
	}
	if same, _ := rotated.Reseal(again, "example.com"); !bytes.Equal(same, again) {
		t.Error("a current value was sealed again")
	}
	if _, err := old.Open(again, "example.com"); err == nil {
		t.Error("the previous key opened a value the new key sealed")
	}
	next, _ := New(key(9))
	if plain, err := next.Open(again, "example.com"); err != nil || string(plain) != "dkim" {
		t.Fatalf("open after the previous key left the ring: %q %v", plain, err)
	}
}

func TestALegacyValueOpensAndReseals(t *testing.T) {
	box, _ := New(key(9) + "," + key(7))
	legacyBox, _ := New(key(7))
	sealed, _ := legacyBox.Seal([]byte("secret"), "l")
	legacyValue := append([]byte{legacy}, sealed[2:]...)
	if plain, err := box.Open(legacyValue, "l"); err != nil || string(plain) != "secret" {
		t.Fatalf("legacy open: %q %v", plain, err)
	}
	if box.Current(legacyValue) {
		t.Fatal("a legacy value is current")
	}
}

func TestRingRefusesARepeatedKey(t *testing.T) {
	if _, err := New(key(7) + "," + key(7)); err == nil {
		t.Fatal("a repeated key was accepted")
	}
	if _, err := New(key(7) + ",short"); err == nil {
		t.Fatal("a bad second key was accepted")
	}
}

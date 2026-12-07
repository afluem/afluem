package links_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/track/links"
)

func keys(t *testing.T, b byte) *links.Keys {
	t.Helper()
	k, err := links.NewKeys(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var queueID = uuid.MustParse("0b9e7f5e-3c1d-4f60-9a43-6a4a2d1e8c11")

func TestTokensCarryWhatTheySign(t *testing.T) {
	k := keys(t, 1)
	open := k.OpenToken(queueID)
	if id, err := k.ParseOpen(open); err != nil || id != queueID {
		t.Fatalf("open token: %v %v", id, err)
	}
	c := links.Click{QueueID: queueID, Link: 300, URL: "https://example.com/pricing?plan=pro&ref=mail"}
	tok := k.ClickToken(c)
	if got, err := k.ParseClick(tok); err != nil || got != c {
		t.Fatalf("click token: %+v %v", got, err)
	}
	if strings.ContainsAny(tok, "+/=") {
		t.Errorf("a token is not URL-safe: %s", tok)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(tok)
	for i := range raw {
		bad := bytes.Clone(raw)
		bad[i] ^= 0x01
		if _, err := k.ParseClick(base64.RawURLEncoding.EncodeToString(bad)); !errors.Is(err, links.ErrToken) {
			t.Fatalf("byte %d changed and the token still opens", i)
		}
	}
	for name, err := range map[string]error{
		"another key":      func() error { _, err := keys(t, 2).ParseClick(tok); return err }(),
		"an open as click": func() error { _, err := k.ParseClick(open); return err }(),
		"a click as open":  func() error { _, err := k.ParseOpen(tok); return err }(),
		"not base64":       func() error { _, err := k.ParseClick("%%%"); return err }(),
		"too short":        func() error { _, err := k.ParseOpen("AQ"); return err }(),
		"a javascript link": func() error {
			_, err := k.ParseClick(k.ClickToken(links.Click{URL: "javascript:alert(1)"}))
			return err
		}(),
	} {
		if !errors.Is(err, links.ErrToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := links.NewKeys("short"); err == nil {
		t.Error("a short secret key gave tracking keys")
	}
}

func TestTokensSignedBeforeARotationStillOpen(t *testing.T) {
	ring := func(bs ...byte) *links.Keys {
		t.Helper()
		var parts []string
		for _, b := range bs {
			parts = append(parts, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)))
		}
		k, err := links.NewKeys(strings.Join(parts, ","))
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	before := ring(1)
	c := links.Click{QueueID: queueID, Link: 2, URL: "https://example.com/a"}
	old, oldOpen := before.ClickToken(c), before.OpenToken(queueID)
	rotated := ring(2, 1)
	if got, err := rotated.ParseClick(old); err != nil || got != c {
		t.Fatalf("a click signed before the rotation: %+v %v", got, err)
	}
	if id, err := rotated.ParseOpen(oldOpen); err != nil || id != queueID {
		t.Fatalf("an open signed before the rotation: %v %v", id, err)
	}
	fresh := rotated.ClickToken(c)
	if _, err := before.ParseClick(fresh); !errors.Is(err, links.ErrToken) {
		t.Fatalf("the previous key opened a token the new key signed: %v", err)
	}
	if _, err := ring(2).ParseClick(old); !errors.Is(err, links.ErrToken) {
		t.Fatalf("a token opened after its key left the ring: %v", err)
	}
}

func TestAMaxURLLinkStaysUnder2000Characters(t *testing.T) {
	target := "https://example.com/" + strings.Repeat("a", links.MaxURL-len("https://example.com/"))
	if !links.Trackable(target) {
		t.Fatal("a target of MaxURL bytes is not trackable")
	}
	tok := keys(t, 1).ClickToken(links.Click{QueueID: queueID, Link: 1 << 20, URL: target})
	if n := len("https://") + 63 + len("/c/") + len(tok); n > 2000 {
		t.Fatalf("a tracked link of a %d-byte target on a 63-character host is %d characters", links.MaxURL, n)
	}
}

func TestTrackable(t *testing.T) {
	for target, want := range map[string]bool{
		"https://example.com/a":  true,
		"HTTP://example.com":     true,
		"mailto:ana@example.com": false,
		"tel:+15550100":          false,
		"#top":                   false,
		"/relative":              false,
		"{{unsubscribe_url}}":    false,
		"https://":               false,
		"https://example.com/" + strings.Repeat("a", links.MaxURL): false,
	} {
		if got := links.Trackable(target); got != want {
			t.Errorf("%.40s: %v, want %v", target, got, want)
		}
	}
}

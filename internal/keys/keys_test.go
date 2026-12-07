package keys

import (
	"strings"
	"testing"
)

func TestGenerateFormatAndHash(t *testing.T) {
	seen := map[string]bool{}
	for _, kind := range []string{"live", "test"} {
		for i := 0; i < 200; i++ {
			g, err := Generate(kind)
			if err != nil {
				t.Fatal(err)
			}
			if !WellFormed(g.Plain) {
				t.Fatalf("malformed key %q", Redact(g.Plain))
			}
			if !strings.HasPrefix(g.Plain, "ctn_"+kind+"_") || g.Prefix != "ctn_"+kind+"_" {
				t.Fatalf("wrong prefix for %s", kind)
			}
			if len(g.Plain) != len(g.Prefix)+BodyLen {
				t.Fatalf("length %d", len(g.Plain))
			}
			if g.Last4 != g.Plain[len(g.Plain)-4:] {
				t.Fatal("last4 mismatch")
			}
			if g.Hash != Hash(g.Plain) || len(g.Hash) != 64 {
				t.Fatal("hash mismatch")
			}
			if seen[g.Plain] {
				t.Fatal("duplicate key")
			}
			seen[g.Plain] = true
		}
	}
}

func TestHashVector(t *testing.T) {
	// FIPS 180-2 test vector.
	if Hash("abc") != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("SHA-256 vector mismatch")
	}
}

func TestBase62Padding(t *testing.T) {
	zero := encodeBase62(make([]byte, 32))
	if zero != strings.Repeat("0", BodyLen) {
		t.Fatalf("zero bytes: %q", zero)
	}
	max := make([]byte, 32)
	for i := range max {
		max[i] = 0xff
	}
	if got := encodeBase62(max); len(got) != BodyLen {
		t.Fatalf("max bytes length %d", len(got))
	}
}

func TestPrefixForRejectsUnknownKind(t *testing.T) {
	if _, err := Generate("prod"); err == nil {
		t.Fatal("expected error")
	}
}

func TestRedactNeverLeaksBody(t *testing.T) {
	g, _ := Generate("live")
	r := Redact(g.Plain)
	if strings.Contains(r, g.Plain[len(g.Prefix):len(g.Plain)-4]) {
		t.Fatal("redacted key leaks body")
	}
	if Redact("Bearer nonsense") != "[invalid]" {
		t.Fatal("invalid input should redact fully")
	}
}

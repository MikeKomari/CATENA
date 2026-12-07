// Package keys generates and hashes API keys.
//
// Format: "ctn_live_" or "ctn_test_" + 32 random bytes in base62, left-padded
// to 43 characters. Only SHA-256(key) in hex is stored.
package keys

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

const (
	PrefixLive = "ctn_live_"
	PrefixTest = "ctn_test_"
	// BodyLen is the base62 length of 32 bytes (ceil(256 / log2(62)) = 43).
	BodyLen = 43
	// MaxActivePerEnvironment allows zero-downtime rotation.
	MaxActivePerEnvironment = 2
)

const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var format = regexp.MustCompile(`^ctn_(live|test)_[0-9A-Za-z]{43}$`)

// Generated is a new key. Plain must be shown once and then discarded.
type Generated struct {
	Plain  string
	Hash   string
	Prefix string
	Last4  string
}

// PrefixFor maps an environment kind to its key prefix.
func PrefixFor(kind string) (string, error) {
	switch kind {
	case "live":
		return PrefixLive, nil
	case "test":
		return PrefixTest, nil
	}
	return "", fmt.Errorf("unknown environment kind %q", kind)
}

// Generate creates a key for an environment kind ("live" or "test").
func Generate(kind string) (Generated, error) {
	prefix, err := PrefixFor(kind)
	if err != nil {
		return Generated{}, err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return Generated{}, fmt.Errorf("read random: %w", err)
	}
	plain := prefix + encodeBase62(b[:])
	return Generated{Plain: plain, Hash: Hash(plain), Prefix: prefix, Last4: plain[len(plain)-4:]}, nil
}

func encodeBase62(b []byte) string {
	n := new(big.Int).SetBytes(b)
	base := big.NewInt(62)
	mod := new(big.Int)
	out := make([]byte, 0, BodyLen)
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		out = append(out, alphabet[mod.Int64()])
	}
	for len(out) < BodyLen {
		out = append(out, alphabet[0])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

// Hash returns hex(SHA-256(key)). A fast hash is enough: keys carry 256 bits
// of randomness (ADR 0005).
func Hash(plain string) string {
	h := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(h[:])
}

// WellFormed reports whether s looks like a Catena key, so malformed
// credentials are rejected without a database lookup.
func WellFormed(s string) bool { return format.MatchString(s) }

// Redact returns a log-safe form: prefix and last 4 characters.
func Redact(s string) string {
	if !WellFormed(s) {
		return "[invalid]"
	}
	return s[:strings.LastIndex(s, "_")+1] + "…" + s[len(s)-4:]
}

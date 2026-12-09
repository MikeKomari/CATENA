// Package checkpoint signs and checks statements of a chain's head
// ("environment E had seq N ending in hash H at time T"), so the chain can be
// verified later on a machine other than the server (ADR 0011).
//
// signature = Ed25519(Domain || JCS(payload)), where payload is
// {version, environment_id, seq, head_hash, issued_at, key_id}.
package checkpoint

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/gowebpki/jcs"

	"github.com/mikekomari/catena-audit/internal/chain"
)

// Version is the only checkpoint format.
const Version = 1

// Domain separates checkpoint signatures from any other use of the key.
const Domain = "catena-checkpoint-v1\n"

// Checkpoint is the signed statement, in the shape the API returns and the
// verifier reads.
type Checkpoint struct {
	Version       int       `json:"version"`
	EnvironmentID uuid.UUID `json:"environment_id"`
	Seq           int64     `json:"seq"`
	HeadHash      string    `json:"head_hash"`
	IssuedAt      string    `json:"issued_at"`
	KeyID         string    `json:"key_id"`
	Signature     string    `json:"signature"`
}

type payload struct {
	Version       int    `json:"version"`
	EnvironmentID string `json:"environment_id"`
	Seq           int64  `json:"seq"`
	HeadHash      string `json:"head_hash"`
	IssuedAt      string `json:"issued_at"`
	KeyID         string `json:"key_id"`
}

// SignedBytes returns exactly the bytes the signature covers.
func (c Checkpoint) SignedBytes() ([]byte, error) {
	raw, err := json.Marshal(payload{
		Version: c.Version, EnvironmentID: c.EnvironmentID.String(), Seq: c.Seq,
		HeadHash: c.HeadHash, IssuedAt: c.IssuedAt, KeyID: c.KeyID,
	})
	if err != nil {
		return nil, err
	}
	canon, err := jcs.Transform(raw)
	if err != nil {
		return nil, err
	}
	return append([]byte(Domain), canon...), nil
}

// KeyID names a public key: the first 16 hex characters of its SHA-256.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// Signer holds the private key. Its String method never reveals it.
type Signer struct {
	priv  ed25519.PrivateKey
	keyID string
}

// NewSigner builds a Signer from a 32-byte seed.
func NewSigner(seed []byte) (*Signer, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("signing seed must be %d bytes", ed25519.SeedSize)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub, _ := priv.Public().(ed25519.PublicKey)
	return &Signer{priv: priv, keyID: KeyID(pub)}, nil
}

// KeyID returns the signing key's id.
func (s *Signer) KeyID() string { return s.keyID }

// PublicKey returns the raw public key.
func (s *Signer) PublicKey() ed25519.PublicKey {
	pub, _ := s.priv.Public().(ed25519.PublicKey)
	return pub
}

// String keeps the key out of logs and fmt output.
func (s *Signer) String() string { return "checkpoint.Signer{key_id:" + s.keyID + "}" }

// Sign builds and signs a checkpoint. issuedAt is truncated to microseconds,
// the precision PostgreSQL stores, so a stored checkpoint re-renders to the
// same signed bytes.
func (s *Signer) Sign(envID uuid.UUID, seq int64, headHash []byte, issuedAt time.Time) (Checkpoint, error) {
	c := Checkpoint{
		Version: Version, EnvironmentID: envID, Seq: seq,
		HeadHash: hex.EncodeToString(headHash),
		IssuedAt: chain.FormatTime(chain.NormalizeTime(issuedAt)),
		KeyID:    s.keyID,
	}
	msg, err := c.SignedBytes()
	if err != nil {
		return Checkpoint{}, err
	}
	c.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, msg))
	return c, nil
}

// Errors from Check.
var (
	ErrVersion   = errors.New("unsupported checkpoint version")
	ErrMalformed = errors.New("malformed checkpoint")
	ErrKeyID     = errors.New("checkpoint was signed by a different key")
	ErrSignature = errors.New("checkpoint signature is not valid")
)

var hexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Check verifies c's signature with pub. It does not look at any events.
func Check(c Checkpoint, pub ed25519.PublicKey) error {
	if c.Version != Version {
		return ErrVersion
	}
	if c.Seq < 1 || !hexHash.MatchString(c.HeadHash) {
		return ErrMalformed
	}
	if _, err := time.Parse(chain.TimeLayout, c.IssuedAt); err != nil {
		return ErrMalformed
	}
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: public key must be %d bytes", ErrMalformed, ed25519.PublicKeySize)
	}
	if c.KeyID != KeyID(pub) {
		return ErrKeyID
	}
	sig, err := base64.StdEncoding.DecodeString(c.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrSignature
	}
	msg, err := c.SignedBytes()
	if err != nil {
		return ErrMalformed
	}
	if !ed25519.Verify(pub, msg, sig) {
		return ErrSignature
	}
	return nil
}

package esign

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/google/uuid"
)

// Keys derives the keys external signing uses from one server secret.
//
// A signer's link token is HMAC(linkKey, recipient id | version). Only its
// SHA-256 is stored, so the database alone cannot rebuild a link, while
// reminders can send the same link again without keeping it anywhere.
// Resending or replacing an email bumps the version, which kills the old link.
//
// The seal key is separate and comes from config with an id, so it can be
// rotated: each envelope records the id of the key that sealed it, and old
// keys stay available for verification.
type Keys struct {
	link    []byte
	code    []byte
	sealID  string
	seal    []byte
	oldSeal map[string][]byte
}

// NewKeys derives the link and code keys from the server secret (JWT_SECRET)
// and takes the seal key from config. oldKeys is "id:key,id:key".
func NewKeys(secret, sealKeyID, sealKey, oldKeys string) Keys {
	d := func(label string) []byte {
		m := hmac.New(sha256.New, []byte(secret))
		m.Write([]byte("360iq-esign|" + label))
		return m.Sum(nil)
	}
	k := Keys{link: d("link"), code: d("code"), oldSeal: map[string][]byte{}}
	sealKey, sealKeyID = strings.TrimSpace(sealKey), strings.TrimSpace(sealKeyID)
	if len(sealKey) >= 16 {
		if sealKeyID == "" {
			sealKeyID = "k1"
		}
		k.sealID, k.seal = sealKeyID, []byte(sealKey)
	}
	for _, pair := range strings.Split(oldKeys, ",") {
		id, key, ok := strings.Cut(strings.TrimSpace(pair), ":")
		if ok && id != "" && len(key) >= 16 {
			k.oldSeal[id] = []byte(key)
		}
	}
	return k
}

// CanSeal reports whether a seal key is configured.
func (k Keys) CanSeal() bool { return len(k.seal) > 0 }

// LinkToken is the secret in a recipient's personal link: 43 URL-safe characters, 256 bits.
func (k Keys) LinkToken(recipientID uuid.UUID, version int) string {
	m := hmac.New(sha256.New, k.link)
	fmt.Fprintf(m, "%s|%d", recipientID, version)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// HashToken is what is stored for a token or session: hex SHA-256.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CodeHash is the stored form of a one-time or access code. Codes are short,
// so they are keyed with a server secret and the recipient: a copy of the
// database is not enough to try them offline.
func (k Keys) CodeHash(recipientID uuid.UUID, code string) string {
	m := hmac.New(sha256.New, k.code)
	fmt.Fprintf(m, "%s|%s", recipientID, normalizeCode(code))
	return hex.EncodeToString(m.Sum(nil))
}

// CodeMatches compares in constant time.
func (k Keys) CodeMatches(recipientID uuid.UUID, code, stored string) bool {
	if stored == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(k.CodeHash(recipientID, code)), []byte(stored)) == 1
}

// Seal is the HMAC over the final hash of a sealed PDF, and the id of the key used.
func (k Keys) Seal(envelopeID, finalHash string) (mac, keyID string) {
	return SealMAC(k.seal, envelopeID, finalHash), k.sealID
}

// SealValid checks a recorded seal with the key it names.
func (k Keys) SealValid(keyID, envelopeID, finalHash, mac string) bool {
	key := k.oldSeal[keyID]
	if keyID == k.sealID && len(k.seal) > 0 {
		key = k.seal
	}
	if len(key) == 0 || mac == "" {
		return false
	}
	return hmac.Equal([]byte(SealMAC(key, envelopeID, finalHash)), []byte(mac))
}

func normalizeCode(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), ""))
}

// NewOneTimeCode is six random digits.
func NewOneTimeCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// NewSessionToken is 32 random bytes, URL-safe.
func NewSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

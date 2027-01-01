package helpers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// Session is who a visitor is. UserID is public and shown to the whole room;
// the secret is the signed token that Sessions.Issue returns.
type Session struct {
	UserID   string `json:"id"`
	UserName string `json:"name"`
}

// Sessions signs and checks login tokens. The token holds the session itself,
// so the server keeps nothing per visitor.
type Sessions struct {
	key []byte
}

// NewSessions derives the signing key from secret. With an empty secret the
// key is random, and a restart logs everyone out.
func NewSessions(secret string) (*Sessions, error) {
	if secret == "" {
		key := make([]byte, sha256.Size)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		return &Sessions{key: key}, nil
	}
	if len(secret) < 32 {
		return nil, errors.New("SESSION_SECRET must be at least 32 characters")
	}
	key := sha256.Sum256([]byte(secret))
	return &Sessions{key: key[:]}, nil
}

// Issue creates a session with a new public id, and its token.
func (s *Sessions) Issue(username string) (Session, string, error) {
	id, err := GenerateSecureRandomString(12)
	if err != nil {
		return Session{}, "", err
	}
	session := Session{UserID: id, UserName: username}
	payload, err := json.Marshal(session)
	if err != nil {
		return Session{}, "", err
	}
	enc := base64.RawURLEncoding
	return session, enc.EncodeToString(payload) + "." + enc.EncodeToString(s.sign(payload)), nil
}

// Open returns the session in a token this server signed.
func (s *Sessions) Open(token string) (Session, bool) {
	payloadPart, signaturePart, ok := strings.Cut(token, ".")
	if !ok {
		return Session{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadPart)
	if err != nil {
		return Session{}, false
	}
	signature, err := base64.RawURLEncoding.DecodeString(signaturePart)
	if err != nil || !hmac.Equal(signature, s.sign(payload)) {
		return Session{}, false
	}
	var session Session
	if err := json.Unmarshal(payload, &session); err != nil {
		return Session{}, false
	}
	return session, true
}

func (s *Sessions) sign(payload []byte) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write(payload)
	return mac.Sum(nil)
}

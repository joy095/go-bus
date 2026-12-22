package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"
)

func GenerateOpaqueToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate opaque token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// HashIPDaily computes a non-reversible daily-rotating HMAC-SHA256 hash of an IP.
func HashIPDaily(secret, ip string, now time.Time) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(now.UTC().Format("2006-01-02")))
	mac.Write([]byte("|"))
	mac.Write([]byte(ip))
	return hex.EncodeToString(mac.Sum(nil))
}
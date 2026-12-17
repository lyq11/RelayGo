package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// AdminEntry is stable across replicas using the same signing key.
// The fragment stays out of web access logs and is not an authentication token.
func AdminEntry(signingKey string) string {
	mac := hmac.New(sha256.New, []byte(signingKey))
	mac.Write([]byte("RelayGo/admin-entry/v1"))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

package auth

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ============================ 密码 ============================

const pbkdf2Iter = 210_000

// HashPassword 生成 pbkdf2-sha256 口令哈希。
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iter, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iter,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(dk)), nil
}

// VerifyPassword 校验口令。
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ============================ JWT (HS256) ============================

type Claims struct {
	SessionVersion int64  `json:"sv"`
	Sub            int64  `json:"sub"`
	Username       string `json:"username"`
	Role           string `json:"role"`
	AccountID      int64  `json:"account_id,omitempty"`
	Iat            int64  `json:"iat"`
	Exp            int64  `json:"exp"`
}

var ErrInvalidToken = errors.New("无效的令牌")

func SignJWT(secret []byte, c Claims) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadJSON, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := header + "." + payload
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}

func VerifyJWT(secret []byte, token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}
	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, ErrInvalidToken
	}
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, ErrInvalidToken
	}
	if c.Exp > 0 && time.Now().Unix() > c.Exp {
		return nil, ErrInvalidToken
	}
	return &c, nil
}

// ============================ API Key ============================

// GenerateAPIKey 生成下游 API Key。
// 返回明文 secret、展示用 prefix、后四位 last4、存储用 hash。
func GenerateAPIKey(pepper, envPrefix string) (secret, prefix, last4, hash string, err error) {
	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return
	}
	secret = envPrefix + hex.EncodeToString(buf)
	prefix = secret[:min(len(secret), len(envPrefix)+6)]
	last4 = secret[len(secret)-4:]
	hash = HashAPIKey(pepper, secret)
	return
}

// HashAPIKey 用带 pepper 的 sha256 作为存储哈希（API Key 本身高熵，无需慢哈希）。
func HashAPIKey(pepper, secret string) string {
	h := sha256.New()
	h.Write([]byte(pepper))
	h.Write([]byte(":"))
	h.Write([]byte(secret))
	return hex.EncodeToString(h.Sum(nil))
}

// RandomToken 生成随机令牌（用于各类 secret）。
func RandomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ============================ 上游 Key 加密 ============================

// DeriveKey 从配置的 secret 派生 32 字节 AES key。
func DeriveKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// Encrypt 使用 AES-256-GCM 加密，返回 nonce||ciphertext。
func Encrypt(key, plaintext []byte) ([]byte, error) {
	block, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, block.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return block.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt 解密 Encrypt 的输出。
func Decrypt(key, blob []byte) ([]byte, error) {
	block, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	ns := block.NonceSize()
	if len(blob) < ns {
		return nil, errors.New("密文长度不合法")
	}
	return block.Open(nil, blob[:ns], blob[ns:], nil)
}

// CC Switch 使用独立的加密域封装已有 Key 的查找值。凭证等同于原 Key，
// 每次请求仍须读取原记录并检查状态、权限和配额。
const switchPrefix = "sk-cc-v1-"

func SwitchCredential(pepper, hash string) (string, error) {
	raw, err := hex.DecodeString(hash)
	if err != nil || len(raw) != sha256.Size || pepper == "" {
		return "", errors.New("invalid key material")
	}
	blob, err := Encrypt(DeriveKey("relaygo/cc-switch/v1\x00"+pepper), raw)
	if err != nil {
		return "", err
	}
	return switchPrefix + base64.RawURLEncoding.EncodeToString(blob), nil
}

// LookupAPIKeyHash 仅用于鉴权，不能用于创建 Key。
func LookupAPIKeyHash(pepper, secret string) string {
	token, wrapped := strings.CutPrefix(secret, switchPrefix)
	if !wrapped {
		return HashAPIKey(pepper, secret)
	}
	if pepper == "" || len(token) != base64.RawURLEncoding.EncodedLen(12+sha256.Size+16) {
		return ""
	}
	blob, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return ""
	}
	raw, err := Decrypt(DeriveKey("relaygo/cc-switch/v1\x00"+pepper), blob)
	if err != nil || len(raw) != sha256.Size {
		return ""
	}
	return hex.EncodeToString(raw)
}

// MaskKey 把上游 key 变成展示用尾号。
func MaskKey(secret string) string {
	if len(secret) <= 8 {
		return "****"
	}
	return "****" + secret[len(secret)-4:]
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

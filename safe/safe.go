// Package safe is the cryptography and the mail that Lif takes from Go.
package safe

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const rounds = 600_000

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, _ := pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	return fmt.Sprintf("pbkdf2$%d$%s$%s", rounds, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func CheckPassword(password, kept string) bool {
	parts := strings.Split(kept, "$")
	if len(parts) != 4 {
		return false
	}
	n, err := strconv.Atoi(parts[1])
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || err1 != nil || err2 != nil {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, n, len(want))
	return err == nil && subtle.ConstantTimeCompare(key, want) == 1
}

// Token is n characters out of an alphabet, each as likely.
func Token(alphabet string, n int) string {
	out := make([]byte, 0, n)
	limit := 256 - 256%len(alphabet)
	b := make([]byte, n)
	for len(out) < n {
		rand.Read(b)
		for _, c := range b {
			if int(c) < limit && len(out) < n {
				out = append(out, alphabet[int(c)%len(alphabet)])
			}
		}
	}
	return string(out)
}

func sealer(secret string) cipher.AEAD {
	key := sha256.Sum256([]byte(secret))
	block, _ := aes.NewCipher(key[:])
	gcm, _ := cipher.NewGCMWithRandomNonce(block)
	return gcm
}

func Seal(secret, text string) string {
	return base64.StdEncoding.EncodeToString(sealer(secret).Seal(nil, nil, []byte(text), nil))
}

func Unseal(secret, sealed string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	text, err := sealer(secret).Open(nil, nil, b, nil)
	if err != nil {
		return "", errors.New("it was not sealed with this secret")
	}
	return string(text), nil
}

// Package secretbox 平台凭证加密（AES-256-GCM）。
// 密钥优先 PIVOTPATH_SECRET_KEY（64 hex / 32 字节）；否则使用 data 目录下的 secret.key（首启生成，0600）。
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// Box 加解密器。
type Box struct{ aead cipher.AEAD }

// New 用 32 字节密钥构造。
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("secretbox: key 必须是 32 字节")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Encrypt 返回 base64(nonce||ciphertext)。
func (b *Box) Encrypt(plain string) (string, error) {
	if b == nil {
		return "", errors.New("secretbox: 未初始化")
	}
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt 解密 Encrypt 的输出。
func (b *Box) Decrypt(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	if b == nil {
		return "", errors.New("secretbox: 未初始化")
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("secretbox: 密文过短")
	}
	plain, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Load 从环境变量或 data 目录读取/生成密钥。
func Load(dataDir string) (*Box, error) {
	if hexKey := os.Getenv("PIVOTPATH_SECRET_KEY"); hexKey != "" {
		k, err := hex.DecodeString(hexKey)
		if err != nil {
			return nil, err
		}
		return New(k)
	}
	path := filepath.Join(dataDir, "secret.key")
	if b, err := os.ReadFile(path); err == nil {
		k, err := hex.DecodeString(string(b))
		if err == nil && len(k) == 32 {
			return New(k)
		}
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(k)), 0o600); err != nil {
		return nil, err
	}
	return New(k)
}

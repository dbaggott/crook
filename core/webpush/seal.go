package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	saltSize = 16
	// recordSize is the one record's announced size, the most a push service
	// has to take.
	recordSize = 4096
	// tokenLife is how long a signed token lasts. Push services refuse one of
	// more than 24 hours.
	tokenLife = 12 * time.Hour
	// contact is where a push service's operator reads what sends to it, which
	// Apple requires a token to say.
	contact = "https://github.com/dbaggott/crook"
)

var b64 = base64.RawURLEncoding

// seal encrypts plain for the browser whose public key and secret these are,
// as RFC 8291 says.
func seal(publicKey, auth, plain []byte) ([]byte, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, saltSize)
	rand.Read(salt)
	return sealWith(key, salt, publicKey, auth, plain)
}

// sealWith is seal with the sender's key and the salt given.
func sealWith(key *ecdh.PrivateKey, salt, publicKey, auth, plain []byte) ([]byte, error) {
	to, err := ecdh.P256().NewPublicKey(publicKey)
	if err != nil {
		return nil, fmt.Errorf("the browser's public key is not valid: %w", err)
	}
	shared, err := key.ECDH(to)
	if err != nil {
		return nil, err
	}
	from := key.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(publicKey)+string(from), 32)
	if err != nil {
		return nil, err
	}
	content, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(content)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(from)))
	out = append(out, from...)
	// 2 marks the last record.
	out = gcm.Seal(out, nonce, append(append([]byte{}, plain...), 2), nil)
	if len(out) > recordSize {
		return nil, fmt.Errorf("a push takes %d bytes, and there is room for %d", len(out), recordSize)
	}
	return out, nil
}

// parseKey returns the key that signs a browser's pushes, from its raw form.
func parseKey(raw []byte) (*ecdsa.PrivateKey, error) {
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		// The cause could tell of the key.
		return nil, errors.New("the browser's signing key is not valid")
	}
	return key, nil
}

// authorization returns the header that lets the holder of key push to a
// subscription made for it at the push service audience, as RFC 8292 says.
func authorization(key *ecdsa.PrivateKey, audience string, now time.Time) (string, error) {
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": now.Add(tokenLife).Unix(), "sub": contact})
	if err != nil {
		return "", err
	}
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + b64.EncodeToString(public), nil
}

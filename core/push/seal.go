package push

import (
	"bytes"
	"fmt"

	"github.com/tink-crypto/tink-go/v2/hybrid"
	"github.com/tink-crypto/tink-go/v2/keyset"
)

// sealContext ties a ciphertext to its use. The app opens it with the same.
const sealContext = "dnbg-inbox push"

// Seal encrypts plain so that only the holder of the private key of publicKey
// can read it. publicKey is a Tink public keyset in its binary form.
func Seal(publicKey, plain []byte) ([]byte, error) {
	handle, err := keyset.ReadWithNoSecrets(keyset.NewBinaryReader(bytes.NewReader(publicKey)))
	if err != nil {
		return nil, fmt.Errorf("the phone's public key is not valid: %w", err)
	}
	enc, err := hybrid.NewHybridEncrypt(handle)
	if err != nil {
		return nil, fmt.Errorf("the phone's public key is not valid: %w", err)
	}
	return enc.Encrypt(plain, []byte(sealContext))
}

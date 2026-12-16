package push

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/tink-crypto/tink-go/v2/hybrid"
	"github.com/tink-crypto/tink-go/v2/insecurecleartextkeyset"
	"github.com/tink-crypto/tink-go/v2/keyset"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

const examples = "../../protocol/examples/"

// sealedExample is event.card.json sealed here, with the private key that
// opens it. The app's tests open the same file.
type sealedExample struct {
	PrivateKey []byte `json:"private_key"`
	Sealed     []byte `json:"sealed"`
}

func readExample(t *testing.T, name string, v any) {
	t.Helper()
	data, err := os.ReadFile(examples + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatal(err)
	}
}

func writeExample(t *testing.T, name string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(examples+name, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testPhone is the phone's side: its private key, and the registration it
// sends.
type testPhone struct {
	private *keyset.Handle
	inbox.RegisterRequest
}

func newPhone(t *testing.T, id string) testPhone {
	t.Helper()
	private, err := keyset.NewHandle(hybrid.DHKEM_X25519_HKDF_SHA256_HKDF_SHA256_AES_128_GCM_Key_Template())
	if err != nil {
		t.Fatal(err)
	}
	return testPhone{private, inbox.RegisterRequest{Phone: id, Token: "token-" + id, PublicKey: publicKey(t, private)}}
}

func publicKey(t *testing.T, private *keyset.Handle) []byte {
	t.Helper()
	public, err := private.Public()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := public.WriteWithNoSecrets(keyset.NewBinaryWriter(&b)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (p testPhone) open(t *testing.T, sealed []byte) ([]byte, error) {
	t.Helper()
	dec, err := hybrid.NewHybridDecrypt(p.private)
	if err != nil {
		t.Fatal(err)
	}
	return dec.Decrypt(sealed, []byte(sealContext))
}

// event opens a message's data.
func (p testPhone) event(t *testing.T, data string) inbox.Event {
	t.Helper()
	sealed, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := p.open(t, sealed)
	if err != nil {
		t.Fatal(err)
	}
	var e inbox.Event
	if err := json.Unmarshal(plain, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// UPDATE_SEALED=1 seals the example again, for a new key, and writes the
// registration of that key.
func TestSealedExample(t *testing.T) {
	var want inbox.Event
	readExample(t, "event.card.json", &want)
	if os.Getenv("UPDATE_SEALED") != "" {
		ph := newPhone(t, "5b0f2c1e-8d0a-4a39-9a51-7f5a3c3d1e42")
		s, err := newSealer(ph.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		data, err := s.data(want)
		if err != nil {
			t.Fatal(err)
		}
		sealed, _ := base64.StdEncoding.DecodeString(data)
		var key bytes.Buffer
		if err := insecurecleartextkeyset.Write(ph.private, keyset.NewBinaryWriter(&key)); err != nil {
			t.Fatal(err)
		}
		writeExample(t, "sealed/event.card.json", sealedExample{key.Bytes(), sealed})
		ph.Token = "example-push-token"
		writeExample(t, "register-request.json", ph.RegisterRequest)
	}
	var ex sealedExample
	readExample(t, "sealed/event.card.json", &ex)
	var reg inbox.RegisterRequest
	readExample(t, "register-request.json", &reg)
	private, err := insecurecleartextkeyset.Read(keyset.NewBinaryReader(bytes.NewReader(ex.PrivateKey)))
	if err != nil {
		t.Fatal(err)
	}
	if got := publicKey(t, private); !bytes.Equal(got, reg.PublicKey) {
		t.Error("the registration's key is not the sealed example's")
	}
	if err := Check(reg); err != nil {
		t.Errorf("the registration is refused: %v", err)
	}
	if got := (testPhone{private: private}).event(t, base64.StdEncoding.EncodeToString(ex.Sealed)); !reflect.DeepEqual(got, want) {
		t.Errorf("the example opens to %+v, want event.card.json", got)
	}
}

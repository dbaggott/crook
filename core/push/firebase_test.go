package push

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testKey returns a key of a project of its own, which gets its access tokens
// at tokenURI.
func testKey(t *testing.T, tokenURI string) Key {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	block := &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(private)}
	return Key{ProjectID: "project", PrivateKeyID: "id", PrivateKey: string(pem.EncodeToMemory(block)), ClientEmail: "sender@project", TokenURI: tokenURI}
}

func writeKey(t *testing.T, k Key, mode os.FileMode) string {
	t.Helper()
	data, err := json.Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "firebase-key.json")
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadKey(t *testing.T) {
	k := testKey(t, "https://example.com/token")
	if got, err := ReadKey(writeKey(t, k, 0o600)); err != nil || got != k {
		t.Errorf("ReadKey: %v", err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644} {
		path := writeKey(t, k, mode)
		got, err := ReadKey(path)
		if err == nil || got != (Key{}) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "chmod 600") {
			t.Errorf("mode %o: err = %v, want one naming the file and the fix", mode, err)
		}
		for _, secret := range []string{"PRIVATE KEY", k.ClientEmail, k.PrivateKey[40:80]} {
			if strings.Contains(fmt.Sprint(err), secret) {
				t.Errorf("mode %o: the error shows %q", mode, secret)
			}
		}
	}
	broken := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(broken, []byte(`{"private_key": secret}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKey(broken); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v, want one that quotes nothing of the file", err)
	}
}

func TestSend(t *testing.T) {
	var sent map[string]any
	status, answer := 200, `{"name":"projects/project/messages/1"}`
	tokenStatus := 200
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(tokenStatus)
		if tokenStatus == 200 {
			io.WriteString(w, `{"access_token":"access","token_type":"Bearer","expires_in":3600}`)
		} else {
			io.WriteString(w, `{"error":"invalid_grant"}`)
		}
	})
	mux.HandleFunc("POST /v1/projects/project/messages:send", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer access" {
			t.Errorf("Authorization = %q", got)
		}
		sent = nil
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		w.WriteHeader(status)
		io.WriteString(w, answer)
	})
	web := httptest.NewServer(mux)
	defer web.Close()
	key := testKey(t, web.URL+"/token")
	f := newFirebase(key, web.URL)

	for high, priority := range map[bool]string{true: "high", false: "normal"} {
		if err := f.Send(t.Context(), Message{Token: "phone", Data: "sealed", High: high}); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(sent)
		want := `{"message":{"android":{"priority":"` + priority + `"},"data":{"push":"sealed"},"token":"phone"}}`
		if !bytes.Equal(got, []byte(want)) {
			t.Errorf("sent %s\nwant %s", got, want)
		}
	}

	status, answer = 404, `{"error":{"code":404,"message":"Requested entity was not found.","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}}`
	if err := f.Send(t.Context(), Message{}); !errors.Is(err, ErrUnregistered) {
		t.Errorf("err = %v, want ErrUnregistered", err)
	}
	status, answer = 503, `busy`
	if err := f.Send(t.Context(), Message{}); err == nil || errors.Is(err, ErrUnregistered) || errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "503") {
		t.Errorf("err = %v, want one naming 503", err)
	}
	for _, status = range []int{400, 403} {
		answer = `{"error":{"code":400,"message":"The registration token is not a valid FCM registration token"}}`
		if err := f.Send(t.Context(), Message{}); !errors.Is(err, ErrRefused) {
			t.Errorf("HTTP %d: err = %v, want ErrRefused", status, err)
		}
	}
	status = 429
	if err := f.Send(t.Context(), Message{}); errors.Is(err, ErrRefused) {
		t.Errorf("HTTP 429: err = %v, want one to try again", err)
	}

	tokenStatus = 400
	if err := newFirebase(key, web.URL).Send(t.Context(), Message{}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "invalid_grant") || strings.Contains(err.Error(), key.PrivateKey[40:80]) {
		t.Errorf("err = %v, want Google's refusal and nothing of the key", err)
	}
}

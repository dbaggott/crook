package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

const (
	firebaseURL = "https://fcm.googleapis.com"
	sendScope   = "https://www.googleapis.com/auth/firebase.messaging"
	// sendTimeout bounds one send, its access token's fetch included.
	sendTimeout = 15 * time.Second
	// maxAnswer bounds how much of Firebase's answer is read.
	maxAnswer = 64 << 10
)

// DataKey names the one entry of a push's data, which holds the sealed
// inbox.Push in base64.
const DataKey = "push"

// Firebase sends messages with a service account key.
type Firebase struct {
	client *http.Client
	url    string
}

// NewFirebase returns a sender for key's project.
func NewFirebase(key Key) *Firebase {
	return newFirebase(key, firebaseURL)
}

func newFirebase(key Key, base string) *Firebase {
	conf := &jwt.Config{
		Email:        key.ClientEmail,
		PrivateKey:   []byte(key.PrivateKey),
		PrivateKeyID: key.PrivateKeyID,
		Scopes:       []string{sendScope},
		TokenURL:     key.TokenURI,
	}
	// The access token's fetch takes its client from the context.
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: sendTimeout})
	client := conf.Client(ctx)
	client.Timeout = sendTimeout
	return &Firebase{client: client, url: base + "/v1/projects/" + url.PathEscape(key.ProjectID) + "/messages:send"}
}

// Message is one push to one phone.
type Message struct {
	// Token is the phone's push token.
	Token string
	// Data is the sealed inbox.Push in base64.
	Data string
	// High wakes a sleeping phone.
	High bool
}

// Send hands m to Firebase, once. It returns ErrUnregistered when the phone's
// token no longer works.
func (f *Firebase) Send(ctx context.Context, m Message) error {
	priority := "normal"
	if m.High {
		priority = "high"
	}
	body, err := json.Marshal(map[string]any{"message": map[string]any{
		"token":   m.Token,
		"data":    map[string]string{DataKey: m.Data},
		"android": map[string]string{"priority": priority},
	}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return sendError(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("read Firebase's answer: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var failed struct {
		Error struct {
			Message string `json:"message"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	// An answer that is not Firebase's own form leaves the status alone to
	// report.
	_ = json.Unmarshal(answer, &failed)
	for _, d := range failed.Error.Details {
		if d.ErrorCode == "UNREGISTERED" {
			return ErrUnregistered
		}
	}
	err = fmt.Errorf("Firebase answered HTTP %d: %s", resp.StatusCode, failed.Error.Message)
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return err
}

// sendError words a failure to reach Firebase or to get an access token
// without the request, which is signed with the key.
func sendError(err error) error {
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) {
		var answer struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(refused.Body, &answer)
		return fmt.Errorf("%w: Google refused this machine's Firebase key: HTTP %d %s", ErrRefused, refused.Response.StatusCode, answer.Error)
	}
	return fmt.Errorf("could not send to Firebase: %w", err)
}

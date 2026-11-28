package registrationreview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxResponseBytes = 16 << 20

func newHTTPClient(seconds int) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// A process-wide proxy setting must not receive local GM/OneBot credentials.
	transport.Proxy = nil
	return &http.Client{
		Transport: transport,
		Timeout:   time.Duration(seconds) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (r *Reviewer) request(ctx context.Context, method, endpoint string, payload any, token string, gm bool) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, errors.New("request encoding failed")
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, errors.New("invalid HTTP request")
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if gm {
		req.SetBasicAuth(r.gmUser, r.gmPassword)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		// Do not expose transport errors: they can contain URLs or credentials.
		return 0, nil, errors.New("HTTP transport failed or timed out")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return resp.StatusCode, nil, errors.New("HTTP response unreadable or too large")
	}
	return resp.StatusCode, data, nil
}

func decodeJSON(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid response JSON")
	}
	return nil
}

func (r *Reviewer) botCall(ctx context.Context, bot botRuntime, action string, payload any, out any) error {
	if payload == nil {
		payload = struct{}{}
	}
	status, data, err := r.request(ctx, http.MethodPost, strings.TrimSuffix(bot.cfg.BaseURL, "/")+"/"+action, payload, bot.token, false)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return errors.New("OneBot HTTP status is not 200")
	}
	var envelope struct {
		Status  string          `json:"status"`
		Retcode *int            `json:"retcode"`
		Data    json.RawMessage `json:"data"`
	}
	if decodeJSON(data, &envelope) != nil || envelope.Status != "ok" || envelope.Retcode == nil || *envelope.Retcode != 0 || len(envelope.Data) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Data), []byte("null")) {
		return errors.New("OneBot failed or returned incomplete data")
	}
	return decodeJSON(envelope.Data, out)
}

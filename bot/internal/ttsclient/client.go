// Package ttsclient talks to Fenrir's text-to-speech service.
package ttsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/TexAlphaWolf/fenrir/internal/audio"
)

// maxAudioBytes caps a single response (about 3 minutes of speech at 64 kbit/s).
const maxAudioBytes = 2 << 20

// Client calls the TTS service over HTTP.
type Client struct {
	baseURL string
	http    *http.Client
}

// New creates a client for the service at baseURL (for example http://tts:8000).
func New(baseURL string) *Client {
	return &Client{baseURL: baseURL, http: &http.Client{Timeout: 60 * time.Second}}
}

// Request is the body of POST /v1/synthesize.
type Request struct {
	Text  string  `json:"text"`
	Voice string  `json:"voice"`
	Speed float64 `json:"speed"`
}

// Synthesize turns text into Opus packets ready for a Discord voice connection.
func (c *Client) Synthesize(ctx context.Context, req Request) ([][]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/synthesize", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "audio/ogg")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("tts service unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("tts service: status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return audio.ReadOpusPackets(io.LimitReader(resp.Body, maxAudioBytes))
}

// Health reports whether the service is up and its model is loaded.
func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("tts service: status %d", resp.StatusCode)
	}
	return nil
}

// Voices returns the voice IDs the service offers.
func (c *Client) Voices(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/voices", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tts service: status %d", resp.StatusCode)
	}
	var body struct {
		Voices []string `json:"voices"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Voices, nil
}

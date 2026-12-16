package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultBaseURL  = "https://generativelanguage.googleapis.com/v1beta"
	maxAttempts     = 3
	maxResponseSize = 4 << 20
)

// Gemini talks to Google's Gemini API over plain HTTPS, using only the standard library.
type Gemini struct {
	// APIKey is sent in a header, never in the URL, so it cannot end up in a logged URL or an
	// error message that quotes one.
	APIKey string
	// Model is the model name, for example "gemini-3.1-flash-lite".
	Model string
	// BaseURL and HTTPClient exist for tests; the zero values use Google and a client with a timeout.
	BaseURL    string
	HTTPClient *http.Client
	// Sleep waits between retries. Tests replace it so they do not really wait.
	Sleep func(ctx context.Context, d time.Duration) error
}

// GenerateJSON implements Generator. It retries when Gemini says it is busy (429 or 503),
// waiting a little longer each time, and gives up after a few attempts.
func (g *Gemini) GenerateJSON(ctx context.Context, req Request) (Response, error) {
	if strings.TrimSpace(g.APIKey) == "" {
		return Response{}, ErrNotConfigured
	}
	body, err := g.buildBody(req)
	if err != nil {
		return Response{}, err
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		resp, retry, err := g.once(ctx, body)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retry || attempt == maxAttempts {
			break
		}
		if err := g.sleep(ctx, time.Duration(attempt*attempt)*2*time.Second); err != nil {
			return Response{}, err
		}
	}
	return Response{}, lastErr
}

func (g *Gemini) buildBody(req Request) ([]byte, error) {
	generationConfig := map[string]any{
		"responseMimeType": "application/json",
		// Temperature 0 asks for the most predictable answer. Extraction should not be creative.
		"temperature": 0,
	}
	if len(req.Schema) > 0 {
		generationConfig["responseJsonSchema"] = req.Schema
	}
	// Pictures go first, then the words about them.
	parts := make([]any, 0, len(req.Images)+1)
	for _, img := range req.Images {
		parts = append(parts, map[string]any{"inline_data": map[string]any{
			"mime_type": img.MimeType,
			"data":      base64.StdEncoding.EncodeToString(img.Data),
		}})
	}
	parts = append(parts, map[string]any{"text": req.Prompt})
	payload := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": parts},
		},
		"generationConfig": generationConfig,
	}
	if req.System != "" {
		payload["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": req.System}}}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("building the model request: %w", err)
	}
	return b, nil
}

// once makes one attempt. The bool says whether trying again could help.
func (g *Gemini) once(ctx context.Context, body []byte) (Response, bool, error) {
	base := g.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	endpoint := base + "/models/" + url.PathEscape(g.Model) + ":generateContent"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Response{}, false, fmt.Errorf("building the model request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", g.APIKey)

	client := g.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return Response{}, false, ctx.Err()
		}
		// The error from net/http repeats the URL; the key is not in it, but the details are
		// not useful to a caller either, so keep only that the service could not be reached.
		return Response{}, true, fmt.Errorf("%w: could not reach the model service", ErrBusy)
	}
	defer httpResp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(httpResp.Body, maxResponseSize))
	if err != nil {
		return Response{}, true, fmt.Errorf("%w: reading the model's reply failed", ErrBusy)
	}

	switch {
	case httpResp.StatusCode == http.StatusTooManyRequests, httpResp.StatusCode == http.StatusServiceUnavailable:
		return Response{}, true, fmt.Errorf("%w (HTTP %d)", ErrBusy, httpResp.StatusCode)
	case httpResp.StatusCode != http.StatusOK:
		return Response{}, false, fmt.Errorf("the model service refused the request (HTTP %d): %s",
			httpResp.StatusCode, apiMessage(raw))
	}
	resp, err := parseGeminiReply(raw)
	return resp, false, err
}

type geminiReply struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	ModelVersion string `json:"modelVersion"`
}

func parseGeminiReply(raw []byte) (Response, error) {
	var reply geminiReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return Response{}, fmt.Errorf("%w: not JSON", ErrBadAnswer)
	}
	if reply.PromptFeedback.BlockReason != "" {
		return Response{}, fmt.Errorf("%w (%s)", ErrRefused, reply.PromptFeedback.BlockReason)
	}
	if len(reply.Candidates) == 0 {
		return Response{}, fmt.Errorf("%w: no answer", ErrBadAnswer)
	}
	c := reply.Candidates[0]
	switch c.FinishReason {
	case "", "STOP":
	case "MAX_TOKENS":
		return Response{}, ErrTruncated
	default:
		// SAFETY, RECITATION, BLOCKLIST and the like.
		return Response{}, fmt.Errorf("%w (%s)", ErrRefused, c.FinishReason)
	}
	var text strings.Builder
	for _, part := range c.Content.Parts {
		text.WriteString(part.Text)
	}
	if strings.TrimSpace(text.String()) == "" {
		return Response{}, fmt.Errorf("%w: empty answer", ErrBadAnswer)
	}
	return Response{Text: text.String(), Model: reply.ModelVersion}, nil
}

// apiMessage pulls the provider's own error text out of {"error":{"message":"..."}}, cut
// short. It describes the request's problem, never contains the key, and helps the developer.
func apiMessage(raw []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Error.Message == "" {
		return "no details"
	}
	msg := e.Error.Message
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}

func (g *Gemini) sleep(ctx context.Context, d time.Duration) error {
	if g.Sleep != nil {
		return g.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

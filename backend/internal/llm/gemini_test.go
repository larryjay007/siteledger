package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const secretKey = "AIzaSy-TEST-KEY-must-never-appear-in-errors"

func okReply(text string) string {
	b, _ := json.Marshal(map[string]any{
		"candidates": []any{map[string]any{
			"content":      map[string]any{"parts": []any{map[string]any{"text": text}}},
			"finishReason": "STOP",
		}},
		"modelVersion": "test-model-1",
	})
	return string(b)
}

func newGemini(server *httptest.Server) *Gemini {
	return &Gemini{
		APIKey: secretKey, Model: "test-model", BaseURL: server.URL,
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
}

func TestGenerateJSONSendsTheRightRequest(t *testing.T) {
	var gotPath, gotKey, gotQuery string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey, gotQuery = r.URL.Path, r.Header.Get("x-goog-api-key"), r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &gotBody)
		io.WriteString(w, okReply(`{"ok":true}`))
	}))
	defer server.Close()

	resp, err := newGemini(server).GenerateJSON(context.Background(), Request{
		System: "rules", Prompt: "the text", Schema: json.RawMessage(`{"type":"object"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != `{"ok":true}` || resp.Model != "test-model-1" {
		t.Errorf("response = %+v", resp)
	}
	if gotPath != "/models/test-model:generateContent" {
		t.Errorf("path = %s", gotPath)
	}
	if gotKey != secretKey {
		t.Error("the key was not sent in the x-goog-api-key header")
	}
	if strings.Contains(gotQuery, "key") || strings.Contains(gotQuery, secretKey) {
		t.Errorf("the key must not be in the URL: %q", gotQuery)
	}
	cfg := gotBody["generationConfig"].(map[string]any)
	if cfg["responseMimeType"] != "application/json" || cfg["temperature"] != float64(0) || cfg["responseJsonSchema"] == nil {
		t.Errorf("generationConfig = %v", cfg)
	}
	if gotBody["systemInstruction"] == nil {
		t.Error("the system instruction was not sent")
	}
}

func TestBusyThenSuccessRetries(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"error":{"message":"high demand"}}`)
			return
		}
		io.WriteString(w, okReply("{}"))
	}))
	defer server.Close()

	if _, err := newGemini(server).GenerateJSON(context.Background(), Request{Prompt: "x"}); err != nil {
		t.Fatalf("expected success on the third attempt: %v", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
}

func TestPersistentBusyGivesUpAsErrBusy(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	_, err := newGemini(server).GenerateJSON(context.Background(), Request{Prompt: "x"})
	if !errors.Is(err, ErrBusy) || calls != maxAttempts {
		t.Errorf("err = %v after %d calls; want ErrBusy after %d", err, calls, maxAttempts)
	}
}

func TestOtherFailuresAreNotRetriedAndNeverLeakTheKey(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"API key not valid"}}`)
	}))
	defer server.Close()

	_, err := newGemini(server).GenerateJSON(context.Background(), Request{Prompt: "x"})
	if err == nil || calls != 1 {
		t.Fatalf("err = %v, calls = %d; a 400 must fail at once", err, calls)
	}
	if strings.Contains(err.Error(), secretKey) {
		t.Error("the API key appeared in an error message")
	}
	if !strings.Contains(err.Error(), "API key not valid") {
		t.Errorf("the provider's reason should be kept for the developer: %v", err)
	}
}

func TestUnreachableServiceDoesNotLeakTheKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close() // nothing is listening any more
	g := &Gemini{APIKey: secretKey, Model: "m", BaseURL: url, Sleep: func(context.Context, time.Duration) error { return nil }}
	_, err := g.GenerateJSON(context.Background(), Request{Prompt: "x"})
	if !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	if err != nil && strings.Contains(err.Error(), secretKey) {
		t.Error("the key leaked")
	}
}

func TestUnusableAnswers(t *testing.T) {
	cases := map[string]struct {
		body string
		want error
	}{
		"cut off":      {`{"candidates":[{"content":{"parts":[{"text":"{\"a\":"}]},"finishReason":"MAX_TOKENS"}]}`, ErrTruncated},
		"safety":       {`{"candidates":[{"finishReason":"SAFETY"}]}`, ErrRefused},
		"blocked":      {`{"promptFeedback":{"blockReason":"OTHER"}}`, ErrRefused},
		"no candidate": {`{"candidates":[]}`, ErrBadAnswer},
		"empty text":   {`{"candidates":[{"content":{"parts":[{"text":"  "}]},"finishReason":"STOP"}]}`, ErrBadAnswer},
		"not json":     {`<html>oops</html>`, ErrBadAnswer},
	}
	for label, c := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, c.body) }))
		_, err := newGemini(server).GenerateJSON(context.Background(), Request{Prompt: "x"})
		server.Close()
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", label, err, c.want)
		}
	}
}

func TestMissingKeyIsReportedWithoutCallingOut(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { atomic.AddInt32(&calls, 1) }))
	defer server.Close()
	g := newGemini(server)
	g.APIKey = "  "
	if _, err := g.GenerateJSON(context.Background(), Request{Prompt: "x"}); !errors.Is(err, ErrNotConfigured) || calls != 0 {
		t.Errorf("err = %v, calls = %d", err, calls)
	}
}

func TestCancellationStopsRetrying(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	g := newGemini(server)
	g.Sleep = func(context.Context, time.Duration) error { cancel(); return ctx.Err() }
	if _, err := g.GenerateJSON(ctx, Request{Prompt: "x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestImagesAreSentBeforeTheText(t *testing.T) {
	var gotBody struct {
		Contents []struct {
			Parts []map[string]any `json:"parts"`
		} `json:"contents"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &gotBody)
		io.WriteString(w, okReply(`{"text":"x"}`))
	}))
	defer server.Close()

	photo := []byte{0xFF, 0xD8, 0xFF, 0x01, 0x02}
	_, err := newGemini(server).GenerateJSON(context.Background(), Request{
		Prompt: "write out the page", Images: []Image{{MimeType: "image/jpeg", Data: photo}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotBody.Contents) != 1 || len(gotBody.Contents[0].Parts) != 2 {
		t.Fatalf("contents = %+v", gotBody.Contents)
	}
	inline, ok := gotBody.Contents[0].Parts[0]["inline_data"].(map[string]any)
	if !ok {
		t.Fatalf("the first part is not the picture: %v", gotBody.Contents[0].Parts[0])
	}
	if inline["mime_type"] != "image/jpeg" || inline["data"] != "/9j/AQI=" {
		t.Errorf("inline_data = %v", inline)
	}
	if gotBody.Contents[0].Parts[1]["text"] != "write out the page" {
		t.Errorf("the second part is not the prompt: %v", gotBody.Contents[0].Parts[1])
	}
}

func TestATextOnlyRequestHasOnePart(t *testing.T) {
	var gotBody struct {
		Contents []struct {
			Parts []map[string]any `json:"parts"`
		} `json:"contents"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &gotBody)
		io.WriteString(w, okReply(`{}`))
	}))
	defer server.Close()
	if _, err := newGemini(server).GenerateJSON(context.Background(), Request{Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if len(gotBody.Contents[0].Parts) != 1 || gotBody.Contents[0].Parts[0]["text"] != "p" {
		t.Errorf("parts = %v", gotBody.Contents[0].Parts)
	}
}

// Package llm is the program's only door to a language model.
//
// Everything else talks to the small Generator interface, so the model provider can change
// without touching extraction, and tests can use a fake instead of a paid network call.
//
// The model is used for reading: messy text, or a photo of a page, into structured JSON. It is
// never asked to add, compare or decide. See docs/ARCHITECTURE.md.
package llm

import (
	"context"
	"encoding/json"
	"errors"
)

// Request is one question for the model.
type Request struct {
	// System sets the rules the model follows.
	System string
	// Prompt is the material to read.
	Prompt string
	// Schema is a JSON Schema the answer must follow. The provider enforces it while the
	// model writes, so the answer is valid JSON of this shape. The shape is still checked
	// again by the caller: a valid shape is not a correct answer.
	Schema json.RawMessage
	// Images are pictures sent with the prompt, for example a photo of a handwritten page.
	Images []Image
}

// Image is one picture sent to the model.
type Image struct {
	// MimeType is "image/jpeg" or "image/png".
	MimeType string
	Data     []byte
}

// Response is the model's answer.
type Response struct {
	// Text is the JSON the model wrote.
	Text string
	// Model is the model that actually answered, as the provider reports it.
	Model string
}

// Generator asks a model for structured JSON.
type Generator interface {
	GenerateJSON(ctx context.Context, req Request) (Response, error)
}

// Errors a caller can tell apart. None of them contain the API key or the request text.
var (
	// ErrNotConfigured means no API key has been set.
	ErrNotConfigured = errors.New("no model API key is configured")
	// ErrBusy means the provider is rate limiting or overloaded and still was after retries.
	ErrBusy = errors.New("the model service is busy")
	// ErrRefused means the provider declined to answer (for example a safety filter).
	ErrRefused = errors.New("the model declined to answer")
	// ErrTruncated means the answer was cut off before it was complete, so it cannot be trusted.
	ErrTruncated = errors.New("the model's answer was cut off")
	// ErrBadAnswer means the provider's reply could not be understood.
	ErrBadAnswer = errors.New("the model's reply could not be understood")
)

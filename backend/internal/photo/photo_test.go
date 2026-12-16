package photo

import (
	"context"
	"errors"
	"strings"
	"testing"

	"siteledger/internal/llm"
)

type fakeModel struct {
	answer string
	err    error
	got    llm.Request
}

func (f *fakeModel) GenerateJSON(_ context.Context, req llm.Request) (llm.Response, error) {
	f.got = req
	return llm.Response{Text: f.answer}, f.err
}

func TestMimeTypeIsDecidedByTheContent(t *testing.T) {
	cases := []struct {
		head []byte
		want string
	}{
		{[]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10}, "image/jpeg"},
		{[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, "image/png"},
		{[]byte("%PDF-1.7"), ""},
		{[]byte("<html>"), ""},
		{[]byte{0xFF, 0xD8}, ""}, // too short to be sure
		{nil, ""},
	}
	for _, c := range cases {
		if got := MimeType(c.head); got != c.want {
			t.Errorf("MimeType(%v) = %q, want %q", c.head, got, c.want)
		}
	}
}

func TestPageSendsThePhotoAndReturnsTheText(t *testing.T) {
	model := &fakeModel{answer: `{"text":"Goods received 16/12/26\r\nY12 rebar 12m ~~95~~ 92 lengths\n"}`}
	photo := []byte{0xFF, 0xD8, 0xFF, 1}
	text, err := (&Reader{Model: model}).Page(context.Background(), "image/jpeg", photo)
	if err != nil {
		t.Fatal(err)
	}
	if text != "Goods received 16/12/26\nY12 rebar 12m ~~95~~ 92 lengths" {
		t.Errorf("text = %q", text)
	}
	if len(model.got.Images) != 1 || model.got.Images[0].MimeType != "image/jpeg" || string(model.got.Images[0].Data) != string(photo) {
		t.Errorf("the photo was not sent: %+v", model.got.Images)
	}
	if !strings.Contains(model.got.System, "Never guess a number") || len(model.got.Schema) == 0 {
		t.Error("the rules or the schema were not sent")
	}
}

func TestPageRefusesUnusableAnswers(t *testing.T) {
	cases := map[string]struct {
		answer string
		want   error
	}{
		"empty text":   {`{"text":"   "}`, ErrNoText},
		"not JSON":     {`the page says hello`, ErrInvalidAnswer},
		"far too long": {`{"text":"` + strings.Repeat("a", maxTextRunes+1) + `"}`, ErrInvalidAnswer},
	}
	for name, c := range cases {
		_, err := (&Reader{Model: &fakeModel{answer: c.answer}}).Page(context.Background(), "image/png", []byte{1})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

func TestPagePassesModelErrorsOn(t *testing.T) {
	_, err := (&Reader{Model: &fakeModel{err: llm.ErrBusy}}).Page(context.Background(), "image/png", []byte{1})
	if !errors.Is(err, llm.ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
}

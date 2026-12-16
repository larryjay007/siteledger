package httpapi

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"siteledger/internal/llm"
	"siteledger/internal/photo"
	"siteledger/internal/store"
)

// fakePhotos stands in for the model that writes out a photographed page.
type fakePhotos struct {
	text    string
	err     error
	calls   int
	gotMime string
	gotData []byte
}

func (f *fakePhotos) Page(_ context.Context, mimeType string, data []byte) (string, error) {
	f.calls++
	f.gotMime, f.gotData = mimeType, append([]byte(nil), data...)
	return f.text, f.err
}

// withPhotos turns on PDF reading, photo reading and (when jobs is not nil) the model queue.
func (e *uploadEnv) withPhotos(t *testing.T, text *fakeText, photos *fakePhotos, jobs Jobs) {
	t.Helper()
	deps := Deps{
		Projects:  &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
		Documents: e.docs,
		Files:     mustLocal(t, e.dir),
		Text:      text,
		Photos:    photos,
	}
	if jobs != nil {
		deps.Jobs = jobs
	}
	e.router = NewRouter(deps)
}

func sampleJPEG(extra int) []byte {
	return append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F'}, bytes.Repeat([]byte{7}, extra)...)
}

func samplePNG(extra int) []byte {
	return append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, bytes.Repeat([]byte{7}, extra)...)
}

const handwritten = "Goods received 16/12/26\nY12 rebar 12m ~~95 lengths~~ 92 lengths"

func TestAPhotoIsWrittenOutAndQueuedLikeAPDF(t *testing.T) {
	env := newUploadEnv(t)
	text, photos, jobs := &fakeText{pages: []string{"never used"}}, &fakePhotos{text: handwritten}, &fakeJobs{}
	env.withPhotos(t, text, photos, jobs)

	content := sampleJPEG(400)
	rec := upload(env, "goods received.jpg", content)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if len(env.docs.added) != 1 || env.docs.added[0].MimeType != "image/jpeg" {
		t.Fatalf("recorded = %+v, want one image/jpeg document", env.docs.added)
	}
	if !strings.HasSuffix(env.docs.added[0].StoredName, ".jpg") {
		t.Errorf("stored name = %q, want a .jpg", env.docs.added[0].StoredName)
	}
	if photos.calls != 1 || photos.gotMime != "image/jpeg" || !bytes.Equal(photos.gotData, content) {
		t.Errorf("the photo reader got %d call(s), type %q, %d bytes", photos.calls, photos.gotMime, len(photos.gotData))
	}
	if text.calls != 0 {
		t.Error("pdftotext was run on a photo")
	}
	if len(env.docs.pages) != 1 || env.docs.pages[0] != handwritten {
		t.Errorf("saved pages = %q, want the written-out text as one page", env.docs.pages)
	}
	if len(jobs.queued) != 1 {
		t.Errorf("queued = %v, want the photo queued for reading", jobs.queued)
	}
}

func TestAPNGIsAcceptedToo(t *testing.T) {
	env := newUploadEnv(t)
	photos := &fakePhotos{text: handwritten}
	env.withPhotos(t, &fakeText{}, photos, nil)
	if rec := upload(env, "page.png", samplePNG(100)); rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if env.docs.added[0].MimeType != "image/png" || !strings.HasSuffix(env.docs.added[0].StoredName, ".png") || photos.gotMime != "image/png" {
		t.Errorf("recorded %+v, reader got %q", env.docs.added[0], photos.gotMime)
	}
}

func TestAPDFIsNeverSentToThePhotoReader(t *testing.T) {
	env := newUploadEnv(t)
	photos := &fakePhotos{text: "x"}
	env.withPhotos(t, &fakeText{pages: []string{"page"}}, photos, nil)
	if rec := upload(env, "x.pdf", samplePDF(10)); rec.Code != http.StatusCreated {
		t.Fatalf("status = %d", rec.Code)
	}
	if photos.calls != 0 || env.docs.added[0].MimeType != "application/pdf" {
		t.Errorf("photo reader calls = %d, type %q", photos.calls, env.docs.added[0].MimeType)
	}
}

func TestPhotosAreRefusedWhenNoReaderIsConfigured(t *testing.T) {
	env := newUploadEnv(t)
	env.withText(t, &fakeText{pages: []string{"page"}}) // PDFs only
	rec := upload(env, "page.jpg", sampleJPEG(50))
	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "Photos cannot be read") {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if files := env.storedFiles(t); len(files) != 0 || len(env.docs.added) != 0 {
		t.Errorf("something was kept: files %v, records %v", files, env.docs.added)
	}
}

func TestAFileNamedLikeAPhotoMustBeOne(t *testing.T) {
	env := newUploadEnv(t)
	photos := &fakePhotos{text: "x"}
	env.withPhotos(t, &fakeText{}, photos, nil)
	rec := upload(env, "page.jpg", []byte("<html><script>alert(1)</script></html>"))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want 415", rec.Code)
	}
	if photos.calls != 0 || len(env.storedFiles(t)) != 0 {
		t.Error("a file that is not a photo was stored or read")
	}
}

func TestAPhotoOverTenMegabytesIsRefusedAndNotKept(t *testing.T) {
	env := newUploadEnv(t)
	photos := &fakePhotos{text: "x"}
	env.withPhotos(t, &fakeText{}, photos, nil)
	rec := upload(env, "big.jpg", sampleJPEG(photo.MaxBytes))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "10 MB") {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if photos.calls != 0 || len(env.storedFiles(t)) != 0 || len(env.docs.added) != 0 {
		t.Error("an oversized photo was kept or read")
	}
}

func TestAPhotoExactlyTenMegabytesIsAccepted(t *testing.T) {
	env := newUploadEnv(t)
	env.withPhotos(t, &fakeText{}, &fakePhotos{text: "x"}, nil)
	head := sampleJPEG(0)
	if rec := upload(env, "edge.jpg", sampleJPEG(photo.MaxBytes-len(head))); rec.Code != http.StatusCreated {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestAPhotoThatCannotBeReadIsKeptAndMarkedFailed(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"nothing legible": {photo.ErrNoText, msgPhotoNoText},
		"service busy":    {llm.ErrBusy, msgPhotoBusy},
		"anything else":   {errors.New("boom"), msgPhotoFailed},
	}
	for name, c := range cases {
		env := newUploadEnv(t)
		jobs := &fakeJobs{}
		env.withPhotos(t, &fakeText{}, &fakePhotos{err: c.err}, jobs)
		rec := upload(env, "page.jpg", sampleJPEG(50))
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s: status = %d", name, rec.Code)
		}
		body := decode(t, rec)
		if body["status"] != "failed" || body["statusMessage"] != c.want {
			t.Errorf("%s: response = %v", name, body)
		}
		if len(jobs.queued) != 0 {
			t.Errorf("%s: a photo that was not written out was queued", name)
		}
		if len(env.storedFiles(t)) != 1 {
			t.Errorf("%s: the original photo was not kept", name)
		}
	}
}

func TestAPhotoIsServedAsTheImageItIs(t *testing.T) {
	env := newUploadEnv(t)
	env.withPhotos(t, &fakeText{}, &fakePhotos{text: handwritten}, nil)
	content := sampleJPEG(300)
	if rec := upload(env, "page.jpg", content); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d", rec.Code)
	}
	rec := serve(env.router, http.MethodGet,
		"/api/projects/"+testProject+"/documents/22222222-2222-2222-2222-222222222222/file", "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("status = %d, same bytes = %v", rec.Code, bytes.Equal(rec.Body.Bytes(), content))
	}
	if h := rec.Header(); h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", h)
	}
}

func TestAnUnknownStoredTypeIsServedAsAPDF(t *testing.T) {
	env := newUploadEnv(t)
	env.withText(t, &fakeText{pages: []string{"p"}})
	if rec := upload(env, "x.pdf", samplePDF(10)); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d", rec.Code)
	}
	d := env.docs.docs["22222222-2222-2222-2222-222222222222"]
	d.MimeType = "text/html" // never accepted at upload; must never be sent back as such
	env.docs.docs[d.ID] = d
	rec := serve(env.router, http.MethodGet,
		"/api/projects/"+testProject+"/documents/22222222-2222-2222-2222-222222222222/file", "")
	if got := rec.Header().Get("Content-Type"); got != "application/pdf" {
		t.Errorf("Content-Type = %q, want application/pdf", got)
	}
}

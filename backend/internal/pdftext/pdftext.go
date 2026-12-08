// Package pdftext reads the text out of a PDF, one string per page.
//
// Why page by page: every value the program later takes from a document is shown next to
// the page and the exact words it came from, so a person can check it against the original.
// That only works if the text is kept per page.
//
// The reading is done by the "pdftotext" program (from Xpdf or Poppler), run as a separate
// process. It is mature, fast and its -table mode keeps the columns of a table on one line,
// which matters here: the quantity and the price on a row must not drift apart. (Poppler's
// -layout is used instead where -table does not exist.) The program
// must be installed wherever the server runs.
package pdftext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Errors a caller can show to a person. They say what is wrong with the file, not how the
// program failed.
var (
	// ErrUnreadable means the file could not be opened as a PDF (damaged or password protected).
	ErrUnreadable = errors.New("the PDF could not be opened")
	// ErrNoText means the PDF opened but holds no text at all, which is what a scan or a photo
	// saved as a PDF looks like. Reading those needs OCR, which this version does not do.
	ErrNoText = errors.New("the PDF contains no readable text")
)

// Extractor turns a PDF into per-page text.
type Extractor interface {
	// Pages returns the text of each page, in order. Page 1 is element 0.
	Pages(ctx context.Context, pdf io.Reader) ([]string, error)
}

const (
	// A document that takes longer than this is not a delivery note.
	defaultTimeout = 30 * time.Second
	// More text than this from one upload means something is wrong; stop rather than fill memory.
	maxOutputBytes = 8 << 20
)

// Pdftotext runs the pdftotext program.
type Pdftotext struct {
	// Binary is the program to run: "pdftotext", or a full path.
	Binary string
	// Timeout caps one run. Zero means the default.
	Timeout time.Duration

	modeOnce sync.Once
	mode     string
	modeErr  error
}

// modeFromVersion picks the option from the program's version banner. Poppler's banner also
// carries Xpdf's copyright line ("Glyph & Cog"), because Poppler began as a fork of Xpdf, so
// "Poppler" has to be checked first.
func modeFromVersion(banner string) string {
	if strings.Contains(banner, "Poppler") {
		return "-layout"
	}
	return "-table"
}

// tableMode returns the option that keeps table rows on one line. Xpdf (what Windows
// installs often provide) calls it -table; Poppler (what Linux packages provide) has no
// such option and its -layout does the same job. Which one is installed is found out once
// by asking the program for its version.
func (p *Pdftotext) tableMode(ctx context.Context, binary string) (string, error) {
	p.modeOnce.Do(func() {
		out, err := exec.CommandContext(ctx, binary, "-v").CombinedOutput()
		if err != nil && len(out) == 0 {
			p.modeErr = fmt.Errorf("running %s: %w", binary, err)
			return
		}
		p.mode = modeFromVersion(string(out))
	})
	return p.mode, p.modeErr
}

// Pages implements Extractor.
//
// The PDF is copied to a temporary file first because this version of pdftotext cannot read
// from standard input. The file is removed again whatever happens.
func (p *Pdftotext) Pages(ctx context.Context, pdf io.Reader) ([]string, error) {
	tmp, err := os.CreateTemp("", "siteledger-*.pdf")
	if err != nil {
		return nil, fmt.Errorf("making a temporary file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, pdf); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("copying the PDF: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("closing the temporary file: %w", err)
	}

	timeout := p.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	binary := p.Binary
	if binary == "" {
		binary = "pdftotext"
	}
	mode, err := p.tableMode(ctx, binary)
	if err != nil {
		return nil, err
	}
	// "-" as the output name sends the text to standard output. The mode keeps table rows
	// together. UTF-8 so names such as "Ọlá" survive.
	cmd := exec.CommandContext(ctx, binary, mode, "-enc", "UTF-8", "-q", tmp.Name(), "-")
	var out limitedBuffer
	cmd.Stdout = &out
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("reading the PDF took too long: %w", ctx.Err())
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			// pdftotext's own codes: 1 cannot open, 2 cannot write, 3 permission (a password).
			if code := exit.ExitCode(); code == 1 || code == 3 {
				return nil, ErrUnreadable
			}
		}
		return nil, fmt.Errorf("running pdftotext: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	if out.overflowed {
		return nil, errors.New("the PDF produced an unreasonable amount of text")
	}

	pages := splitPages(out.String())
	if len(pages) == 0 || allBlank(pages) {
		return nil, ErrNoText
	}
	return pages, nil
}

// splitPages cuts pdftotext's output into pages. The program ends every page with a form
// feed character, so the piece after the last one is empty and is dropped.
func splitPages(raw string) []string {
	parts := strings.Split(raw, "\f")
	if n := len(parts); n > 0 && strings.TrimSpace(parts[n-1]) == "" {
		parts = parts[:n-1]
	}
	pages := make([]string, len(parts))
	for i, part := range parts {
		pages[i] = clean(part)
	}
	return pages
}

// clean makes page text safe to store and tidy to show: valid UTF-8, no NUL characters
// (PostgreSQL refuses them in text), Unix line endings and no trailing spaces.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func allBlank(pages []string) bool {
	for _, p := range pages {
		if strings.TrimSpace(p) != "" {
			return false
		}
	}
	return true
}

// limitedBuffer collects output but stops growing at maxOutputBytes.
type limitedBuffer struct {
	buf        bytes.Buffer
	overflowed bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > maxOutputBytes {
		l.overflowed = true
		// Report the bytes as written so the program is not killed by a write error;
		// they are simply dropped, and the caller checks overflowed.
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) String() string { return l.buf.String() }

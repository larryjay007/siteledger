package pdftext

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitPages(t *testing.T) {
	got := splitPages("page one\n\fpage two\n\f")
	if len(got) != 2 || got[0] != "page one" || got[1] != "page two" {
		t.Errorf("splitPages = %q", got)
	}
	// A blank page in the middle stays, so page numbers keep matching the document.
	got = splitPages("one\f\fthree\f")
	if len(got) != 3 || got[1] != "" || got[2] != "three" {
		t.Errorf("a blank middle page must be kept: %q", got)
	}
	if got := splitPages(""); len(got) != 0 {
		t.Errorf("empty output = %q, want no pages", got)
	}
}

func TestModeFromVersion(t *testing.T) {
	// Real banners: Poppler repeats Xpdf's copyright line, which once fooled the detection.
	poppler := "pdftotext version 26.01.0\nCopyright 2005-2026 The Poppler Developers - http://poppler.freedesktop.org\nCopyright 1996-2011, 2022 Glyph & Cog, LLC"
	xpdf := "pdftotext version 4.00\nCopyright 1996-2017 Glyph & Cog, LLC"
	if got := modeFromVersion(poppler); got != "-layout" {
		t.Errorf("Poppler banner -> %s, want -layout", got)
	}
	if got := modeFromVersion(xpdf); got != "-table" {
		t.Errorf("Xpdf banner -> %s, want -table", got)
	}
}

func TestCleanMakesTextSafeToStore(t *testing.T) {
	in := "a\x00b  \r\nline two\t\rline three\xff\xfe"
	got := clean(in)
	if strings.Contains(got, "\x00") {
		t.Error("a NUL character survived: PostgreSQL would refuse the page")
	}
	if strings.Contains(got, "\r") || strings.Contains(got, "  \n") {
		t.Errorf("line endings or trailing spaces not tidied: %q", got)
	}
	if !strings.Contains(got, "\uFFFD") {
		t.Error("invalid UTF-8 should be replaced, not kept or dropped silently")
	}
}

// The remaining tests run the real program against the committed sample documents. They
// are skipped where pdftotext is not installed, but fail in CI, where it must be.
func realExtractor(t *testing.T) *Pdftotext {
	t.Helper()
	if _, err := exec.LookPath("pdftotext"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pdftotext is not installed in CI: the extraction tests must run there")
		}
		t.Skip("pdftotext is not installed")
	}
	return &Pdftotext{}
}

func sample(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "samples", "pdfs", rel))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadsTheSampleInvoice(t *testing.T) {
	pages, err := realExtractor(t).Pages(context.Background(), bytes.NewReader(sample(t, "A-normal/04-invoice.pdf")))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 {
		t.Fatalf("got %d pages, want 1", len(pages))
	}
	for _, want := range []string{"INV-2026-3340", "OKAFOR STEEL LIMITED", "SYNTHETIC DEMO DOCUMENT"} {
		if !strings.Contains(pages[0], want) {
			t.Errorf("page text is missing %q:\n%s", want, pages[0])
		}
	}
}

// The reason -table is used: on a table row, the quantity and the amounts must stay on the
// same line as the description, so the row can be read as a row.
func TestTableRowsStayOnOneLine(t *testing.T) {
	pages, err := realExtractor(t).Pages(context.Background(), bytes.NewReader(sample(t, "B-quantity-discrepancy/03-site-receiving-report.pdf")))
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for _, line := range strings.Split(pages[0], "\n") {
		if strings.Contains(line, "Y12 bars") {
			row = line
		}
	}
	if row == "" {
		t.Fatalf("no line mentions the material:\n%s", pages[0])
	}
	if !strings.Contains(row, "92") {
		t.Errorf("the received quantity 92 is not on the material's line: %q", row)
	}
}

func TestEveryScenarioDocumentIsReadable(t *testing.T) {
	ex := realExtractor(t)
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", "samples", "pdfs", "*", "*.pdf"))
	if len(files) != 22 {
		t.Fatalf("found %d sample PDFs, want 22", len(files))
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		pages, err := ex.Pages(context.Background(), bytes.NewReader(b))
		if err != nil || len(pages) != 1 || !strings.Contains(pages[0], "SYNTHETIC") {
			t.Errorf("%s: pages=%d err=%v", filepath.Base(f), len(pages), err)
		}
	}
}

func TestDamagedAndNotPDFInputIsUnreadable(t *testing.T) {
	ex := realExtractor(t)
	for label, content := range map[string][]byte{
		"not a pdf":      []byte("hello"),
		"truncated pdf":  sample(t, "A-normal/04-invoice.pdf")[:300],
		"signature only": []byte("%PDF-1.4\n"),
	} {
		_, err := ex.Pages(context.Background(), bytes.NewReader(content))
		if !errors.Is(err, ErrUnreadable) && !errors.Is(err, ErrNoText) {
			t.Errorf("%s: error = %v, want ErrUnreadable or ErrNoText", label, err)
		}
	}
}

func TestMissingProgramIsAnOrdinaryErrorNotAPanic(t *testing.T) {
	_, err := (&Pdftotext{Binary: "definitely-not-installed-xyz"}).Pages(context.Background(), strings.NewReader("%PDF-1.4"))
	if err == nil || errors.Is(err, ErrUnreadable) {
		t.Errorf("error = %v; a missing program is a server problem, not a bad file", err)
	}
}

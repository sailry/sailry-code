package codedesktop

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDemoDocumentsValid(t *testing.T) {
	dir := t.TempDir()
	if err := writeDemoDocuments(dir); err != nil {
		t.Fatalf("writeDemoDocuments: %v", err)
	}

	pdfBytes, err := os.ReadFile(filepath.Join(dir, "docs", "release-overview.pdf"))
	if err != nil {
		t.Fatalf("read pdf: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) || !bytes.Contains(pdfBytes, []byte("xref\n")) || !bytes.Contains(pdfBytes, []byte("%%EOF")) {
		t.Fatalf("invalid pdf structure (len=%d)", len(pdfBytes))
	}

	for _, rel := range []string{"docs/architecture-spec.docx", "docs/release-metrics.xlsx", "docs/launch-review.pptx"} {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("open zip %s: %v", rel, err)
		}
		if len(zr.File) == 0 {
			t.Fatalf("empty zip %s", rel)
		}
		for _, f := range zr.File {
			if !strings.HasSuffix(f.Name, ".xml") && !strings.HasSuffix(f.Name, ".rels") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open %s/%s: %v", rel, f.Name, err)
			}
			raw, _ := io.ReadAll(rc)
			rc.Close()
			var v any
			if err := xml.Unmarshal(raw, &v); err != nil {
				t.Fatalf("invalid xml %s/%s: %v", rel, f.Name, err)
			}
		}
	}
}

package browserrender

import (
	"context"
	"testing"

	"dockpipe/src/lib/domain/browser"
)

type printFixtureEngine struct {
	Engine
	data []byte
}

func (engine printFixtureEngine) PrintPDF(context.Context, browser.PrintOptions) ([]byte, error) {
	return engine.data, nil
}

func TestRendererPDFEnforcesSizeAndChunkBounds(t *testing.T) {
	var pdf rendererPDF
	data := make([]byte, browser.MaxPDFBytes)
	copy(data, "%PDF-")
	view := pdf.print(t.Context(), printFixtureEngine{data: data}, nil)
	if !view.Ready || !validPrintResult(Command{Kind: "print"}, view) {
		t.Fatalf("PDF at export limit was rejected: %s", view.Message)
	}
	pinned := *view.PDF
	input := browser.PDFRead{SHA256: pinned.SHA256, Offset: pinned.Size - 1}
	view = pdf.read(&input)
	if !view.Ready || !validPrintResult(Command{Kind: "print-read", ReadPDF: &input}, view) || len(view.PDFChunk.Data) != 1 {
		t.Fatal("final chunk did not end at the PDF boundary")
	}
	view.PDFChunk.Offset--
	if validPrintResult(Command{Kind: "print-read", ReadPDF: &input}, view) {
		t.Fatal("accepted PDF data from a different offset")
	}

	view = pdf.print(t.Context(), printFixtureEngine{data: append(data, 0)}, nil)
	if view.Ready || pdf.export != pinned {
		t.Fatal("an oversized PDF replaced the existing complete export")
	}
	input.Offset = pinned.Size
	if view := pdf.read(&input); view.Ready {
		t.Fatal("accepted an offset outside the export")
	}
}

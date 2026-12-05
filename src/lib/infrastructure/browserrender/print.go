package browserrender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"dockpipe/src/lib/domain/browser"
)

var errPDFTooLarge = errors.New("browser PDF exceeds the export limit")

type pdfEngine interface {
	PrintPDF(context.Context, browser.PrintOptions) ([]byte, error)
}

type rendererPDF struct {
	export browser.PDFExport
	data   []byte
}

func (pdf *rendererPDF) print(ctx context.Context, engine Engine, options *browser.PrintOptions) View {
	printer, supported := engine.(pdfEngine)
	if !supported {
		return View{Message: "This browser renderer does not support PDF export."}
	}
	var request browser.PrintOptions
	if options != nil {
		request = *options
	}
	data, err := printer.PrintPDF(ctx, request)
	if errors.Is(err, errPDFTooLarge) || len(data) > browser.MaxPDFBytes {
		return View{Message: "The PDF exceeds the 2 MiB export limit."}
	}
	if err != nil || !isPDF(data) {
		return View{Message: "The browser could not print the active tab to PDF."}
	}
	digest := sha256.Sum256(data)
	pdf.export = browser.PDFExport{SHA256: hex.EncodeToString(digest[:]), Size: len(data)}
	pdf.data = data
	return View{Ready: true, PDF: &pdf.export}
}

func (pdf rendererPDF) read(input *browser.PDFRead) View {
	if input == nil || len(pdf.data) == 0 || input.SHA256 != pdf.export.SHA256 ||
		input.Offset < 0 || input.Offset >= len(pdf.data) {
		return View{Message: "The PDF export or requested offset is unavailable in this session."}
	}
	end := min(len(pdf.data), input.Offset+browser.PDFChunkBytes)
	return View{Ready: true, PDFChunk: &browser.PDFChunk{
		PDFExport: pdf.export, Offset: input.Offset, Data: pdf.data[input.Offset:end],
	}}
}

func validPrintResult(command Command, view View) bool {
	switch {
	case view.PDF != nil:
		return command.Kind == "print" && view.Ready && view.PDFChunk == nil && validPDFExport(*view.PDF)
	case view.PDFChunk != nil:
		chunk := view.PDFChunk
		input := command.ReadPDF
		return command.Kind == "print-read" && view.Ready && input != nil && validPDFExport(chunk.PDFExport) &&
			chunk.SHA256 == input.SHA256 && chunk.Offset == input.Offset && chunk.Offset >= 0 && chunk.Offset < chunk.Size &&
			len(chunk.Data) == min(browser.PDFChunkBytes, chunk.Size-chunk.Offset) && (chunk.Offset != 0 || isPDF(chunk.Data))
	default:
		return !view.Ready || (command.Kind != "print" && command.Kind != "print-read")
	}
}

func validPDFExport(pdf browser.PDFExport) bool {
	if len(pdf.SHA256) != sha256.Size*2 || pdf.Size < len("%PDF-") || pdf.Size > browser.MaxPDFBytes {
		return false
	}
	_, err := hex.DecodeString(pdf.SHA256)
	return err == nil
}

func isPDF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("%PDF-"))
}

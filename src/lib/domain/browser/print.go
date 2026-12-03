package browser

const (
	MaxPDFBytes   = 2 << 20
	PDFChunkBytes = 16 << 10
)

type PrintOptions struct {
	Landscape  bool `json:"landscape,omitempty"`
	Background bool `json:"background,omitempty"`
}

type PDFExport struct {
	SHA256 string `json:"sha256"`
	Size   int    `json:"size"`
}

type PDFRead struct {
	SHA256 string `json:"sha256"`
	Offset int    `json:"offset"`
}

type PDFChunk struct {
	PDFExport
	Offset int    `json:"offset"`
	Data   []byte `json:"data"`
}

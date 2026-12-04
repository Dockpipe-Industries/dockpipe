package browser

const (
	MaxScreenshotBytes   = 2 << 20
	ScreenshotChunkBytes = 16 << 10
)

type ScreenshotExport struct {
	SHA256 string `json:"sha256"`
	Size   int    `json:"size"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type ScreenshotRead struct {
	SHA256 string `json:"sha256"`
	Offset int    `json:"offset"`
}

type ScreenshotChunk struct {
	ScreenshotExport
	Offset int    `json:"offset"`
	Data   []byte `json:"data"`
}

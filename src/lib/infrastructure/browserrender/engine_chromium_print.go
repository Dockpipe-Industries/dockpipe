//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"encoding/base64"
	"errors"

	"dockpipe/src/lib/domain/browser"
)

func (engine *chromiumEngine) PrintPDF(ctx context.Context, options browser.PrintOptions) ([]byte, error) {
	var data []byte
	err := engine.operate(ctx, func(ctx context.Context) error {
		session := engine.sessionID
		var response struct {
			Stream string `json:"stream"`
		}
		closeStream := func(cleanup context.Context) error {
			if response.Stream == "" {
				return errors.New("no PDF stream from Chromium")
			}
			params := map[string]string{"handle": response.Stream}
			return engine.control.request(cleanup, session, "IO.close", params, nil)
		}
		params := map[string]any{
			"transferMode": "ReturnAsStream", "landscape": options.Landscape, "printBackground": options.Background,
		}
		err := engine.acquireResource(ctx, session, "Page.printToPDF", params, &response, closeStream)
		if err != nil {
			return err
		}
		if response.Stream == "" {
			return errors.New("no PDF stream from Chromium")
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), chromiumCleanupTimeout)
			defer cancel()
			_ = closeStream(cleanup)
		}()

		data, err = engine.readPDFStream(ctx, response.Stream)
		return err
	})
	return data, err
}

func (engine *chromiumEngine) readPDFStream(ctx context.Context, handle string) ([]byte, error) {
	var data []byte
	for {
		var response struct {
			Data   string `json:"data"`
			Base64 bool   `json:"base64Encoded"`
			EOF    bool   `json:"eof"`
		}
		size := min(64<<10, browser.MaxPDFBytes-len(data)+1)
		err := engine.request(ctx, "IO.read", map[string]any{"handle": handle, "size": size}, &response)
		if err != nil {
			return nil, err
		}
		chunk := []byte(response.Data)
		if response.Base64 {
			chunk, err = base64.StdEncoding.DecodeString(response.Data)
			if err != nil {
				return nil, err
			}
		}
		if len(chunk) > browser.MaxPDFBytes-len(data) {
			return nil, errPDFTooLarge
		}
		if len(chunk) > size || (len(chunk) == 0 && !response.EOF) {
			return nil, errors.New("invalid Chromium PDF stream chunk")
		}
		data = append(data, chunk...)
		if response.EOF {
			return data, nil
		}
	}
}

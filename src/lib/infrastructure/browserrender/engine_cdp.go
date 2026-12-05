//go:build linux && (amd64 || arm64)

package browserrender

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// Leave room for a complete RGBA capture and its base64 envelope so an
// over-budget PNG can be rejected without discarding the control session.
const maxCDPFrameBytes = (4*maxViewportWidth*maxViewportHeight+2)/3*4 + (128 << 10)

type cdpResponse struct {
	ID        uint64          `json:"id"`
	SessionID string          `json:"sessionId"`
	Result    json.RawMessage `json:"result"`
	Error     *engineCDPError `json:"error"`
}

type engineCDPError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	method  string
}

func (failure *engineCDPError) Error() string {
	return fmt.Sprintf("Chromium %s failed (code %d)", failure.method, failure.Code)
}

type engineCDP struct {
	input     *os.File
	output    *os.File
	responses chan cdpResponse
	done      chan struct{}
	closeOnce sync.Once
	nextID    uint64
}

func newEngineCDP(input, output *os.File) *engineCDP {
	client := &engineCDP{
		input:     input,
		output:    output,
		responses: make(chan cdpResponse),
		done:      make(chan struct{}),
	}
	go client.readResponses()

	return client
}

func (client *engineCDP) close() {
	client.closeOnce.Do(func() {
		close(client.done)
		_ = client.input.Close()
		_ = client.output.Close()
	})
}

func (client *engineCDP) readResponses() {
	defer client.close()

	scanner := bufio.NewScanner(client.output)
	scanner.Buffer(make([]byte, 16<<10), maxCDPFrameBytes)
	scanner.Split(splitCDPFrame)
	for scanner.Scan() {
		var response cdpResponse
		if err := json.Unmarshal(scanner.Bytes(), &response); err != nil {
			return
		}
		if response.ID == 0 {
			continue
		}

		select {
		case client.responses <- response:
		case <-client.done:
			return
		}
	}
}

func splitCDPFrame(data []byte, atEOF bool) (int, []byte, error) {
	if end := bytes.IndexByte(data, 0); end >= 0 {
		return end + 1, data[:end], nil
	}
	if atEOF && len(data) != 0 {
		return 0, nil, errors.New("incomplete Chromium control frame")
	}

	return 0, nil, nil
}

// request is serialized by the renderer so a sequence of input events remains ordered.
func (client *engineCDP) request(ctx context.Context, sessionID, method string, params, result any) error {
	id, err := client.sendRequest(ctx, sessionID, method, params)
	if err != nil {
		return err
	}

	response, err := client.waitResponse(ctx, id, sessionID)
	if err != nil {
		return err
	}
	return response.decode(method, result)
}

func (client *engineCDP) sendRequest(ctx context.Context, sessionID, method string, params any) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	client.nextID++
	request := struct {
		ID        uint64 `json:"id"`
		SessionID string `json:"sessionId,omitempty"`
		Method    string `json:"method"`
		Params    any    `json:"params,omitempty"`
	}{ID: client.nextID, SessionID: sessionID, Method: method, Params: params}

	payload, err := json.Marshal(request)
	if err != nil {
		return 0, fmt.Errorf("encode Chromium %s command: %w", method, err)
	}

	deadline, _ := ctx.Deadline()
	if err := client.input.SetWriteDeadline(deadline); err != nil {
		return 0, fmt.Errorf("set Chromium control write deadline: %w", err)
	}
	writeCancelled := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		_ = client.input.SetWriteDeadline(time.Now())
		close(writeCancelled)
	})
	_, writeErr := client.input.Write(append(payload, 0))
	if !stopCancel() {
		<-writeCancelled
	}
	if writeErr != nil {
		client.close()
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("send Chromium %s command: %w", method, writeErr)
	}

	return request.ID, nil
}

func (client *engineCDP) waitResponse(ctx context.Context, id uint64, sessionID string) (cdpResponse, error) {
	for {
		select {
		case response := <-client.responses:
			if response.ID == id && response.SessionID == sessionID {
				return response, nil
			}
		case <-client.done:
			return cdpResponse{}, errors.New("the Chromium control pipe closed")
		case <-ctx.Done():
			return cdpResponse{}, ctx.Err()
		}
	}
}

func (response cdpResponse) decode(method string, result any) error {
	if response.Error != nil {
		response.Error.method = method
		return response.Error
	}
	if result != nil {
		if err := json.Unmarshal(response.Result, result); err != nil {
			return fmt.Errorf("decode Chromium %s result: %w", method, err)
		}
	}
	return nil
}

package browserrender

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	browsercontract "dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
)

const SessionVersion = "dockpipe.browser.render/v1"
const maxCommand = 8 << 10
const maxImage = MaxCaptureBytes
const maxReply = 3 << 20
const sessionLimit = 25 * time.Minute
const exchangeTimeout = 10 * time.Second

type Command = browsercontract.Command
type View = browsercontract.View

type hello struct {
	Schema     string `json:"schema"`
	Role       string `json:"role"`
	Secret     string `json:"secret"`
	Credential string `json:"credential,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

func (greeting hello) valid() bool {
	decoded, err := hex.DecodeString(greeting.Secret)
	return greeting.Schema == SessionVersion && err == nil && len(decoded) == sha256.Size &&
		(greeting.Role == "control" || greeting.Role == "egress") &&
		(greeting.Width == 0 && greeting.Height == 0 ||
			greeting.Width >= 1 && greeting.Width <= maxViewportWidth && greeting.Height >= 1 && greeting.Height <= maxViewportHeight)
}

func readMessage(reader io.Reader, limit uint32, output any) error {
	var length uint32
	if err := binary.Read(reader, binary.BigEndian, &length); err != nil {
		return err
	}
	if length == 0 || length > limit {
		return errors.New("browser message exceeds its limit")
	}

	data := make([]byte, length)
	if _, err := io.ReadFull(reader, data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return errors.New("invalid browser message")
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("extra data in browser message")
	}
	return nil
}

func writeMessage(writer io.Writer, limit uint32, value any) error {
	data, err := encodeMessage(limit, value)
	if err != nil {
		return err
	}
	return writeEncodedMessage(writer, data)
}

func encodeMessage(limit uint32, value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(data) > maxReply || uint64(len(data)) > uint64(limit) {
		return nil, errors.New("browser message is too large")
	}
	return data, nil
}

func writeEncodedMessage(writer io.Writer, data []byte) error {
	size := len(data)
	if size > maxReply {
		return errors.New("browser message is too large")
	}
	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], uint32(size))
	if err := writeChunk(writer, prefix[:]); err != nil {
		return err
	}
	// A relay Write is one binary WebSocket message.
	for len(data) > 0 {
		chunk := min(len(data), contract.MaxNetworkFrame)
		if err := writeChunk(writer, data[:chunk]); err != nil {
			return err
		}
		data = data[chunk:]
	}
	return nil
}

func writeChunk(writer io.Writer, data []byte) error {
	written, err := writer.Write(data)
	if err == nil && written != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func validAddress(text string) bool {
	if len(text) == 0 || len(text) > 2048 || strings.ContainsAny(text, "\r\n\t\\") {
		return false
	}
	address, err := url.Parse(text)
	if err != nil || address.Opaque != "" || address.User != nil || address.Hostname() == "" {
		return false
	}

	port := address.Port()
	switch address.Scheme {
	case "http":
		if port == "" {
			port = strconv.Itoa(80)
		}
	case "https":
		if port == "" {
			port = strconv.Itoa(443)
		}
	default:
		return false
	}

	return contract.ValidateNetworkAddress(net.JoinHostPort(address.Hostname(), port)) == nil
}

package desktopviewer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// The mobile viewer speaks the remote-desktop provider's encrypted channel and
// independently decodable lossless media profile.
const desktopChannelVersion = "dockpipe.desktop.channel/v2"
const desktopLosslessALPN = "dockpipe.desktop.bgra-zlib/v1"
const desktopHeartbeat byte = 240
const desktopHello byte = 241
const desktopCapture byte = 242
const desktopVideo byte = 1
const desktopInput byte = 2
const desktopEnvelopeBytes = 9
const desktopMaximumMedia = 2 << 20

type desktopHelloMessage struct {
	Schema    string                    `json:"schema"`
	Reference contract.DesktopReference `json:"reference"`
	Role      string                    `json:"role"`
	Mode      string                    `json:"mode"`
}

type desktopCaptureProfile struct {
	Codec     string `json:"codec"`
	Quality   string `json:"quality"`
	FrameRate int    `json:"frame_rate"`
}

func newDesktopIdentity() (tls.Certificate, string, error) {
	publicKey, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", errors.New("could not generate the desktop viewer identity")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, "", errors.New("could not generate the desktop certificate serial")
	}

	now := time.Now()
	certificate := &x509.Certificate{
		SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	encoded, err := x509.CreateCertificate(rand.Reader, certificate, certificate, publicKey, key)
	if err != nil {
		return tls.Certificate{}, "", errors.New("could not generate the desktop viewer certificate")
	}

	fingerprint := sha256.Sum256(encoded)
	return tls.Certificate{Certificate: [][]byte{encoded}, PrivateKey: key}, hex.EncodeToString(fingerprint[:]), nil
}

func desktopClientTLS(identity tls.Certificate, peerPin string) (*tls.Config, error) {
	config, err := remoteidentity.PinnedServerTrust(peerPin, "", func(state tls.ConnectionState) error {
		if state.Version != tls.VersionTLS13 || state.DidResume ||
			state.NegotiatedProtocol != desktopLosslessALPN || len(state.PeerCertificates) != 1 ||
			state.PeerCertificates[0].PublicKeyAlgorithm != x509.Ed25519 {
			return errors.New("incompatible encrypted desktop channel")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	config.MaxVersion = tls.VersionTLS13
	config.Certificates = []tls.Certificate{identity}
	config.NextProtos = []string{desktopLosslessALPN}
	return config, nil
}

type desktopBinaryRelay interface {
	Read(context.Context) ([]byte, error)
	Write(context.Context, []byte) error
	Close() error
}

// The authenticated WebSocket carries TLS ciphertext chunks as binary messages.
// TLS reads one ordered stream with a single partially read chunk retained.
type desktopRelayStream struct {
	ctx           context.Context
	relay         desktopBinaryRelay
	readBuffer    []byte
	deadlineMutex sync.Mutex
	readDeadline  time.Time
	writeDeadline time.Time
}

func (stream *desktopRelayStream) Read(output []byte) (int, error) {
	if len(output) == 0 {
		return 0, nil
	}
	if len(stream.readBuffer) == 0 {
		stream.deadlineMutex.Lock()
		deadline := stream.readDeadline
		stream.deadlineMutex.Unlock()

		ctx, stop := context.WithDeadline(stream.ctx, deadline)
		chunk, err := stream.relay.Read(ctx)
		stop()
		if err != nil {
			return 0, err
		}
		if len(chunk) == 0 || len(chunk) > contract.MaxDesktopRelayFrame {
			return 0, errors.New("invalid encrypted desktop relay chunk")
		}
		stream.readBuffer = chunk
	}
	copied := copy(output, stream.readBuffer)
	stream.readBuffer = stream.readBuffer[copied:]
	return copied, nil
}

func (stream *desktopRelayStream) Write(payload []byte) (int, error) {
	stream.deadlineMutex.Lock()
	deadline := stream.writeDeadline
	stream.deadlineMutex.Unlock()

	ctx, stop := context.WithDeadline(stream.ctx, deadline)
	defer stop()

	written := 0
	for len(payload) > 0 {
		size := min(len(payload), contract.MaxDesktopRelayFrame)
		if err := stream.relay.Write(ctx, payload[:size]); err != nil {
			return written, err
		}
		written += size
		payload = payload[size:]
	}
	return written, nil
}

func (stream *desktopRelayStream) Close() error         { return stream.relay.Close() }
func (stream *desktopRelayStream) LocalAddr() net.Addr  { return desktopRelayAddress("viewer") }
func (stream *desktopRelayStream) RemoteAddr() net.Addr { return desktopRelayAddress("worker") }

func (stream *desktopRelayStream) SetDeadline(until time.Time) error {
	stream.deadlineMutex.Lock()
	defer stream.deadlineMutex.Unlock()

	stream.readDeadline = until
	stream.writeDeadline = until
	return nil
}

func (stream *desktopRelayStream) SetReadDeadline(until time.Time) error {
	stream.deadlineMutex.Lock()
	defer stream.deadlineMutex.Unlock()

	stream.readDeadline = until
	return nil
}

func (stream *desktopRelayStream) SetWriteDeadline(until time.Time) error {
	stream.deadlineMutex.Lock()
	defer stream.deadlineMutex.Unlock()

	stream.writeDeadline = until
	return nil
}

type desktopRelayAddress string

func (address desktopRelayAddress) Network() string { return "dockpipe-desktop-relay" }
func (address desktopRelayAddress) String() string  { return string(address) }

func receiveDesktopMedia(
	parent context.Context, relay desktopBinaryRelay, open contract.DesktopOpen,
	identity tls.Certificate, peerPin string, frames chan<- Frame,
	input <-chan Input, inputDeadline func() (time.Time, error),
) error {
	config, err := desktopClientTLS(identity, peerPin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)

	raw := &desktopRelayStream{ctx: ctx, relay: relay}
	_ = raw.SetDeadline(time.Now().Add(8 * time.Second))
	connection := tls.Client(raw, config)
	if err := connection.HandshakeContext(ctx); err != nil {
		return errors.New("the host could not start the verified encrypted lossless channel")
	}
	if err := negotiateDesktopViewer(connection, open.Reference(), open.Mode); err != nil {
		return err
	}

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		cancel(writeDesktopRecords(ctx, connection, input, inputDeadline))
	}()
	defer func() {
		cancel(nil)
		<-writerDone
	}()

	var previousSequence uint64
	for sequence := uint64(4); sequence != 0; sequence++ {
		_ = connection.SetReadDeadline(time.Now().Add(15 * time.Second))
		kind, payload, err := readDesktopEnvelope(connection, sequence, desktopMaximumMedia)
		if err != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return errors.New("the encrypted desktop stream ended")
		}
		if kind == desktopHeartbeat && len(payload) == 0 {
			continue
		}
		if kind != desktopVideo {
			return errors.New("the desktop received an unexpected record")
		}

		frame, err := decodeFrame(payload, previousSequence)
		if err != nil {
			return err
		}
		previousSequence = frame.Sequence
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case frames <- frame:
		}
	}
	return errors.New("the encrypted desktop sequence ended")
}

func negotiateDesktopViewer(connection io.ReadWriter, reference contract.DesktopReference, mode string) error {
	hello := desktopHelloMessage{Schema: desktopChannelVersion, Reference: reference, Role: "viewer", Mode: mode}
	encoded, _ := json.Marshal(hello)
	if err := writeDesktopEnvelope(connection, 1, desktopHello, encoded); err != nil {
		return errors.New("could not identify the desktop viewer")
	}
	kind, payload, err := readDesktopEnvelope(connection, 1, contract.MaxDesktopParameters)
	hello.Role = "worker"
	var peer desktopHelloMessage
	if err != nil || kind != desktopHello || remote.Decode(payload, &peer) != nil || peer != hello {
		return errors.New("the encrypted desktop session identity changed")
	}

	profile := desktopCaptureProfile{Codec: "bgra-zlib", Quality: "low", FrameRate: 15}
	encoded, _ = json.Marshal(profile)
	for sequence := uint64(2); sequence <= 3; sequence++ {
		if err := writeDesktopEnvelope(connection, sequence, desktopCapture, encoded); err != nil {
			return errors.New("could not request the lossless desktop capture")
		}
		kind, payload, err := readDesktopEnvelope(connection, sequence, contract.MaxDesktopParameters)
		var agreed desktopCaptureProfile
		if err != nil || kind != desktopCapture || remote.Decode(payload, &agreed) != nil || agreed != profile {
			return errors.New("the host changed the desktop capture profile")
		}
	}
	return nil
}

func writeDesktopEnvelope(writer io.Writer, sequence uint64, kind byte, payload []byte) error {
	payloadBytes := len(payload)
	if payloadBytes > desktopMaximumMedia {
		return errors.New("desktop record exceeds its bounds")
	}

	var header [4 + desktopEnvelopeBytes]byte
	binary.BigEndian.PutUint32(header[:4], uint32(payloadBytes)+desktopEnvelopeBytes)
	header[4] = kind
	binary.BigEndian.PutUint64(header[5:], sequence)
	record := append(header[:], payload...)

	written, err := writer.Write(record)
	if written != len(record) && err == nil {
		return io.ErrShortWrite
	}
	return err
}

func readDesktopEnvelope(reader io.Reader, sequence uint64, maximum int) (byte, []byte, error) {
	if maximum < 0 || maximum > desktopMaximumMedia {
		return 0, nil, errors.New("desktop record limit is invalid")
	}

	var header [4 + desktopEnvelopeBytes]byte
	if _, err := io.ReadFull(reader, header[:4]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(header[:4])
	if size < desktopEnvelopeBytes || size > uint32(maximum)+desktopEnvelopeBytes {
		return 0, nil, errors.New("desktop record exceeds its bounds")
	}
	if _, err := io.ReadFull(reader, header[4:]); err != nil {
		return 0, nil, err
	}
	if binary.BigEndian.Uint64(header[5:]) != sequence {
		return 0, nil, errors.New("desktop record sequence changed")
	}

	payload := make([]byte, int(size)-desktopEnvelopeBytes)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, nil, err
	}
	return header[4], payload, nil
}

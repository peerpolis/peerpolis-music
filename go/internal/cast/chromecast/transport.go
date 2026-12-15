package chromecast

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	vcast "github.com/vishen/go-chromecast/cast"
	pb "github.com/vishen/go-chromecast/cast/proto"
	"google.golang.org/protobuf/encoding/protowire"
)

const (
	namespaceHeartbeat = "urn:x-cast:com.google.cast.tp.heartbeat"

	defaultDialTimeout      = 5 * time.Second
	defaultKeepAlive        = 15 * time.Second
	defaultWriteTimeout     = 5 * time.Second
	defaultHeartbeatEvery   = 5 * time.Second
	defaultHeartbeatTimeout = 15 * time.Second
	maxCastFrameBytes       = 1 << 20 // 1 MiB safety cap on CASTV2 frame length
)

// contextStarter is an optional extension on vcast.Conn that honors context
// cancellation during the TLS handshake.
type contextStarter interface {
	StartContext(ctx context.Context, addr string, port int) error
}

// transportDialFunc opens the underlying stream (TLS in production, net.Pipe in tests).
type transportDialFunc func(ctx context.Context, addr string, port int) (net.Conn, error)

// transportOptions configures Transport timing and dialing (primarily for hermetic tests).
type transportOptions struct {
	dial             transportDialFunc
	heartbeatEvery   time.Duration
	heartbeatTimeout time.Duration
	writeTimeout     time.Duration
	now              func() time.Time
}

// Transport is a thin, context-aware pure-Go CASTV2 TLS transport implementing
// vcast.Conn with serialized 4-byte big-endian protobuf framing, outbound
// PING / incoming PING->PONG heartbeats, and immediate EOF / timeout closure of
// MsgChan().
type Transport struct {
	mu      sync.Mutex
	writeMu sync.Mutex

	conn         net.Conn
	started      bool
	closed       bool
	debug        bool
	lastActivity time.Time

	cancel   context.CancelFunc
	readDone chan struct{}
	hbDone   chan struct{}

	recvCh    chan *pb.CastMessage
	closeOnce sync.Once

	dial             transportDialFunc
	heartbeatEvery   time.Duration
	heartbeatTimeout time.Duration
	writeTimeout     time.Duration
	now              func() time.Time
}

// NewTransport constructs a production CASTV2 TLS transport with 5 s PING and
// 15 s dead-socket timeout.
func NewTransport() *Transport {
	return newTransportWithOptions(transportOptions{})
}

func newTransportWithOptions(opts transportOptions) *Transport {
	if opts.dial == nil {
		opts.dial = defaultCastDial
	}
	if opts.heartbeatEvery <= 0 {
		opts.heartbeatEvery = defaultHeartbeatEvery
	}
	if opts.heartbeatTimeout <= 0 {
		opts.heartbeatTimeout = 3 * opts.heartbeatEvery
	}
	if opts.writeTimeout <= 0 {
		opts.writeTimeout = defaultWriteTimeout
	}
	if opts.now == nil {
		opts.now = time.Now
	}
	return &Transport{
		recvCh:           make(chan *pb.CastMessage, 32),
		dial:             opts.dial,
		heartbeatEvery:   opts.heartbeatEvery,
		heartbeatTimeout: opts.heartbeatTimeout,
		writeTimeout:     opts.writeTimeout,
		now:              opts.now,
	}
}

func defaultCastDial(ctx context.Context, addr string, port int) (net.Conn, error) {
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{
			Timeout:   defaultDialTimeout,
			KeepAlive: defaultKeepAlive,
		},
		Config: &tls.Config{
			// Chromecast receivers present device-signed certificates without SANs;
			// CASTV2 uses TLS solely for transport framing on the local LAN.
			InsecureSkipVerify: true, //nolint:gosec
		},
	}
	target := net.JoinHostPort(addr, strconv.Itoa(port))
	return dialer.DialContext(ctx, "tcp", target)
}

// Start implements vcast.Conn.
func (t *Transport) Start(addr string, port int) error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultDialTimeout)
	defer cancel()
	return t.StartContext(ctx, addr, port)
}

// StartContext dials the receiver honoring ctx, then launches the read and
// heartbeat goroutines.
func (t *Transport) StartContext(ctx context.Context, addr string, port int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return errors.New("transport closed")
	}
	if t.started {
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()

	dialCtx, cancelDial := context.WithTimeout(ctx, defaultDialTimeout)
	conn, err := t.dial(dialCtx, addr, port)
	cancelDial()
	if err != nil {
		return err
	}

	t.mu.Lock()
	if t.closed || t.started {
		t.mu.Unlock()
		_ = conn.Close()
		if t.closed {
			return errors.New("transport closed")
		}
		return nil
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	readDone := make(chan struct{})
	hbDone := make(chan struct{})
	t.conn = conn
	t.started = true
	t.cancel = cancel
	t.readDone = readDone
	t.hbDone = hbDone
	t.lastActivity = t.now()
	t.mu.Unlock()

	go t.readLoop(loopCtx, conn, readDone)
	go t.heartbeatLoop(loopCtx, conn, hbDone)
	return nil
}

// MsgChan implements vcast.Conn. It is closed exactly once when the connection
// terminates (EOF, read error, heartbeat timeout, or Close).
func (t *Transport) MsgChan() chan *pb.CastMessage { return t.recvCh }

// Close implements vcast.Conn. It is safe to call concurrently and repeatedly.
func (t *Transport) Close() error {
	t.mu.Lock()
	if t.closed {
		readDone := t.readDone
		hbDone := t.hbDone
		t.mu.Unlock()
		waitDone(readDone)
		waitDone(hbDone)
		return nil
	}
	t.closed = true
	conn := t.conn
	cancel := t.cancel
	started := t.started
	readDone := t.readDone
	hbDone := t.hbDone
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var closeErr error
	if conn != nil {
		closeErr = conn.Close()
	}
	if !started {
		t.closeOnce.Do(func() { close(t.recvCh) })
		return closeErr
	}
	waitDone(readDone)
	waitDone(hbDone)
	return closeErr
}

func waitDone(ch chan struct{}) {
	if ch == nil {
		return
	}
	<-ch
}

// SetDebug implements vcast.Conn.
func (t *Transport) SetDebug(debug bool) {
	t.mu.Lock()
	t.debug = debug
	t.mu.Unlock()
}

// LocalAddr implements vcast.Conn.
func (t *Transport) LocalAddr() (string, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil || conn.LocalAddr() == nil {
		return "", errors.New("not connected")
	}
	raw := conn.LocalAddr().String()
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return host, nil
	}
	return raw, nil
}

// RemoteAddr implements vcast.Conn.
func (t *Transport) RemoteAddr() (string, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil || conn.RemoteAddr() == nil {
		return "", errors.New("not connected")
	}
	raw := conn.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return host, nil
	}
	return raw, nil
}

// RemotePort implements vcast.Conn.
func (t *Transport) RemotePort() (string, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil || conn.RemoteAddr() == nil {
		return "", errors.New("not connected")
	}
	_, port, err := net.SplitHostPort(conn.RemoteAddr().String())
	return port, err
}

// Send implements vcast.Conn.
func (t *Transport) Send(_ int, payload vcast.Payload, sourceID, destinationID, namespace string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal cast payload: %w", err)
	}
	return t.writeUTF8(sourceID, destinationID, namespace, string(raw))
}

func (t *Transport) writeUTF8(sourceID, destinationID, namespace, payload string) error {
	t.mu.Lock()
	conn := t.conn
	closed := t.closed
	t.mu.Unlock()
	if closed || conn == nil {
		return errors.New("connection closed")
	}
	msg := &pb.CastMessage{
		ProtocolVersion: pb.CastMessage_CASTV2_1_0.Enum(),
		SourceId:        &sourceID,
		DestinationId:   &destinationID,
		Namespace:       &namespace,
		PayloadType:     pb.CastMessage_STRING.Enum(),
		PayloadUtf8:     &payload,
	}
	encoded := marshalCastMessage(msg)
	if len(encoded) == 0 || len(encoded) > maxCastFrameBytes {
		return errors.New("cast frame out of bounds")
	}
	frame := make([]byte, 4+len(encoded))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(encoded)))
	copy(frame[4:], encoded)

	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.writeTimeout > 0 {
		_ = conn.SetWriteDeadline(t.now().Add(t.writeTimeout))
	}
	_, err := writeAll(conn, frame)
	return err
}

func writeAll(w io.Writer, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := w.Write(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (t *Transport) readLoop(ctx context.Context, conn net.Conn, done chan struct{}) {
	defer func() {
		t.mu.Lock()
		cancel := t.cancel
		t.closed = true
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		_ = conn.Close()
		t.closeOnce.Do(func() { close(t.recvCh) })
		close(done)
	}()

	var lenBuf [4]byte
	for {
		if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
			return
		}
		length := binary.BigEndian.Uint32(lenBuf[:])
		if length == 0 || length > maxCastFrameBytes {
			return
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(conn, payload); err != nil {
			return
		}
		msg, err := unmarshalCastMessage(payload)
		if err != nil {
			continue
		}
		t.mu.Lock()
		t.lastActivity = t.now()
		t.mu.Unlock()

		if t.handleHeartbeat(msg) {
			continue
		}
		select {
		case t.recvCh <- msg:
		case <-ctx.Done():
			return
		}
	}
}

func (t *Transport) handleHeartbeat(msg *pb.CastMessage) bool {
	if msg == nil || msg.GetNamespace() != namespaceHeartbeat {
		return false
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(msg.GetPayloadUtf8()), &head); err != nil {
		return true
	}
	switch strings.ToUpper(strings.TrimSpace(head.Type)) {
	case "PING":
		src := msg.GetDestinationId()
		if src == "" {
			src = senderID
		}
		dst := msg.GetSourceId()
		if dst == "" {
			dst = receiverID
		}
		_ = t.writeUTF8(src, dst, namespaceHeartbeat, `{"type":"PONG"}`)
	case "PONG":
		// lastActivity was already refreshed on receipt.
	}
	return true
}

func (t *Transport) heartbeatLoop(ctx context.Context, conn net.Conn, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(t.heartbeatEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.mu.Lock()
			idleFor := t.now().Sub(t.lastActivity)
			t.mu.Unlock()
			if idleFor >= t.heartbeatTimeout {
				// Dead socket: close conn so readLoop unblocks and closes MsgChan().
				_ = conn.Close()
				return
			}
			if err := t.writeUTF8(senderID, receiverID, namespaceHeartbeat, `{"type":"PING"}`); err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

// marshalCastMessage encodes a CASTV2 proto2 CastMessage (cast_channel.proto)
// using protowire so zero extra protobuf runtime dependencies are required.
func marshalCastMessage(m *pb.CastMessage) []byte {
	var out []byte
	ver := pb.CastMessage_CASTV2_1_0
	if m.ProtocolVersion != nil {
		ver = *m.ProtocolVersion
	}
	out = protowire.AppendTag(out, 1, protowire.VarintType)
	out = protowire.AppendVarint(out, uint64(ver))

	out = protowire.AppendTag(out, 2, protowire.BytesType)
	out = protowire.AppendString(out, m.GetSourceId())

	out = protowire.AppendTag(out, 3, protowire.BytesType)
	out = protowire.AppendString(out, m.GetDestinationId())

	out = protowire.AppendTag(out, 4, protowire.BytesType)
	out = protowire.AppendString(out, m.GetNamespace())

	pt := pb.CastMessage_STRING
	if m.PayloadType != nil {
		pt = *m.PayloadType
	}
	out = protowire.AppendTag(out, 5, protowire.VarintType)
	out = protowire.AppendVarint(out, uint64(pt))

	if m.PayloadUtf8 != nil {
		out = protowire.AppendTag(out, 6, protowire.BytesType)
		out = protowire.AppendString(out, *m.PayloadUtf8)
	}
	if len(m.PayloadBinary) > 0 {
		out = protowire.AppendTag(out, 7, protowire.BytesType)
		out = protowire.AppendBytes(out, m.PayloadBinary)
	}
	return out
}

// unmarshalCastMessage decodes a CASTV2 proto2 CastMessage.
func unmarshalCastMessage(raw []byte) (*pb.CastMessage, error) {
	msg := &pb.CastMessage{}
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.VarintType {
				return nil, errors.New("invalid protocol_version wire type")
			}
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			pv := pb.CastMessage_ProtocolVersion(v)
			msg.ProtocolVersion = &pv
			b = b[m:]
		case 2:
			if typ != protowire.BytesType {
				return nil, errors.New("invalid source_id wire type")
			}
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			msg.SourceId = &v
			b = b[m:]
		case 3:
			if typ != protowire.BytesType {
				return nil, errors.New("invalid destination_id wire type")
			}
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			msg.DestinationId = &v
			b = b[m:]
		case 4:
			if typ != protowire.BytesType {
				return nil, errors.New("invalid namespace wire type")
			}
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			msg.Namespace = &v
			b = b[m:]
		case 5:
			if typ != protowire.VarintType {
				return nil, errors.New("invalid payload_type wire type")
			}
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			pt := pb.CastMessage_PayloadType(v)
			msg.PayloadType = &pt
			b = b[m:]
		case 6:
			if typ != protowire.BytesType {
				return nil, errors.New("invalid payload_utf8 wire type")
			}
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			msg.PayloadUtf8 = &v
			b = b[m:]
		case 7:
			if typ != protowire.BytesType {
				return nil, errors.New("invalid payload_binary wire type")
			}
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			cp := make([]byte, len(v))
			copy(cp, v)
			msg.PayloadBinary = cp
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return nil, protowire.ParseError(m)
			}
			b = b[m:]
		}
	}
	return msg, nil
}

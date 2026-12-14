package chromecast

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	vcast "github.com/vishen/go-chromecast/cast"
	pb "github.com/vishen/go-chromecast/cast/proto"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
)

func readPipeCastFrame(conn net.Conn) (*pb.CastMessage, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(lenBuf[:])
	buf := make([]byte, length)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return nil, err
	}
	return unmarshalCastMessage(buf)
}

func writePipeCastFrame(conn net.Conn, sourceID, destID, ns string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	text := string(raw)
	msg := &pb.CastMessage{
		ProtocolVersion: pb.CastMessage_CASTV2_1_0.Enum(),
		SourceId:        &sourceID,
		DestinationId:   &destID,
		Namespace:       &ns,
		PayloadType:     pb.CastMessage_STRING.Enum(),
		PayloadUtf8:     &text,
	}
	encoded := marshalCastMessage(msg)
	frame := make([]byte, 4+len(encoded))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(encoded)))
	copy(frame[4:], encoded)
	_, err = writeAll(conn, frame)
	return err
}

func TestM66_11HeartbeatPingsAndDetectsDeadSocket(t *testing.T) {
	t.Parallel()

	t.Run("heartbeat_timeout_emits_lost", func(t *testing.T) {
		t.Parallel()
		clientConn, serverConn := net.Pipe()
		defer serverConn.Close()

		var (
			dialCount   atomic.Int32
			pingsSeen   atomic.Int32
			pongsSeen   atomic.Int32
			answerPongs atomic.Bool
			mu          sync.Mutex
			transportID = "transport-pipe-1"
		)
		answerPongs.Store(true)

		// Minimal CASTV2 receiver over net.Pipe.
		serverDone := make(chan struct{})
		go func() {
			defer close(serverDone)
			for {
				msg, err := readPipeCastFrame(serverConn)
				if err != nil {
					return
				}
				var head struct {
					Type      string `json:"type"`
					RequestID int    `json:"requestId"`
				}
				_ = json.Unmarshal([]byte(msg.GetPayloadUtf8()), &head)
				switch msg.GetNamespace() {
				case namespaceHeartbeat:
					if head.Type == "PING" {
						pingsSeen.Add(1)
						if answerPongs.Load() {
							_ = writePipeCastFrame(serverConn, receiverID, senderID, namespaceHeartbeat, map[string]any{"type": "PONG"})
						}
					} else if head.Type == "PONG" {
						pongsSeen.Add(1)
					}
				case namespaceReceiver:
					if head.Type == "GET_STATUS" || head.Type == "LAUNCH" {
						mu.Lock()
						tid := transportID
						mu.Unlock()
						resp := vcast.ReceiverStatusResponse{
							PayloadHeader: vcast.PayloadHeader{Type: "RECEIVER_STATUS", RequestId: head.RequestID},
						}
						resp.Status.Applications = []vcast.Application{{AppId: DefaultMediaReceiverAppID, TransportId: tid}}
						_ = writePipeCastFrame(serverConn, receiverID, senderID, namespaceReceiver, resp)
					}
				case namespaceMedia:
					if head.Type == "LOAD" || head.Type == "GET_STATUS" {
						_ = writePipeCastFrame(serverConn, transportID, senderID, namespaceMedia, vcast.MediaStatusResponse{
							PayloadHeader: vcast.PayloadHeader{Type: "MEDIA_STATUS", RequestId: head.RequestID},
							Status: []vcast.Media{{
								MediaSessionId: 1,
								PlayerState:    "PLAYING",
								CurrentTime:    5,
								Media:          vcast.MediaItem{Duration: 240},
							}},
						})
					}
				}
			}
		}()

		events := make(chan cast.Event, 32)
		session := NewSession(func(ev cast.Event) {
			select {
			case events <- ev:
			default:
			}
		}, time.Now, func() vcast.Conn {
			n := dialCount.Add(1)
			return newTransportWithOptions(transportOptions{
				dial: func(ctx context.Context, addr string, port int) (net.Conn, error) {
					if n > 1 {
						// Reconnect attempt fails (device offline).
						return nil, errors.New("device unreachable")
					}
					return clientConn, nil
				},
				heartbeatEvery:   30 * time.Millisecond,
				heartbeatTimeout: 90 * time.Millisecond,
				writeTimeout:     500 * time.Millisecond,
			})
		})
		session.SetTimeouts(400*time.Millisecond, 800*time.Millisecond)
		// Long poll interval so ONLY the heartbeat timeout triggers EventLost.
		session.SetPollInterval(10 * time.Second)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}

		// Verify incoming PING is answered with PONG.
		if err := writePipeCastFrame(serverConn, receiverID, senderID, namespaceHeartbeat, map[string]any{"type": "PING"}); err != nil {
			t.Fatalf("write server PING: %v", err)
		}
		deadline := time.Now().Add(1 * time.Second)
		for time.Now().Before(deadline) && (pingsSeen.Load() < 2 || pongsSeen.Load() < 1) {
			time.Sleep(10 * time.Millisecond)
		}
		if pingsSeen.Load() < 2 {
			t.Fatalf("outbound PINGs observed = %d, want >= 2", pingsSeen.Load())
		}
		if pongsSeen.Load() < 1 {
			t.Fatalf("PONG replies observed = %d, want >= 1", pongsSeen.Load())
		}
		if !session.Connected() || !session.Active() {
			t.Fatalf("session dropped while heartbeats were healthy")
		}

		// Stop answering PONGs -> Transport must time out and Session must emit EventLost.
		answerPongs.Store(false)
		ev := waitEvent(t, events, cast.EventLost, 2*time.Second)
		if ev.ErrorCode != "renderer_lost" {
			t.Fatalf("lost event = %+v", ev)
		}
		if session.Connected() {
			t.Fatal("session still reports Connected() after heartbeat timeout")
		}
		if session.Active() {
			t.Fatal("session still reports Active() after heartbeat timeout")
		}
		<-serverDone
	})

	t.Run("tcp_eof_emits_lost_immediately", func(t *testing.T) {
		t.Parallel()
		clientConn, serverConn := net.Pipe()
		var dialCount atomic.Int32

		go func() {
			for {
				msg, err := readPipeCastFrame(serverConn)
				if err != nil {
					return
				}
				var head struct {
					Type      string `json:"type"`
					RequestID int    `json:"requestId"`
				}
				_ = json.Unmarshal([]byte(msg.GetPayloadUtf8()), &head)
				switch msg.GetNamespace() {
				case namespaceReceiver:
					if head.Type == "GET_STATUS" || head.Type == "LAUNCH" {
						resp := vcast.ReceiverStatusResponse{
							PayloadHeader: vcast.PayloadHeader{Type: "RECEIVER_STATUS", RequestId: head.RequestID},
						}
						resp.Status.Applications = []vcast.Application{{AppId: DefaultMediaReceiverAppID, TransportId: "transport-eof-1"}}
						_ = writePipeCastFrame(serverConn, receiverID, senderID, namespaceReceiver, resp)
					}
				case namespaceMedia:
					if head.Type == "LOAD" || head.Type == "GET_STATUS" {
						_ = writePipeCastFrame(serverConn, "transport-eof-1", senderID, namespaceMedia, vcast.MediaStatusResponse{
							PayloadHeader: vcast.PayloadHeader{Type: "MEDIA_STATUS", RequestId: head.RequestID},
							Status: []vcast.Media{{
								MediaSessionId: 1,
								PlayerState:    "PLAYING",
								CurrentTime:    12,
								Media:          vcast.MediaItem{Duration: 240},
							}},
						})
					}
				}
			}
		}()

		events := make(chan cast.Event, 32)
		session := NewSession(func(ev cast.Event) {
			select {
			case events <- ev:
			default:
			}
		}, time.Now, func() vcast.Conn {
			n := dialCount.Add(1)
			return newTransportWithOptions(transportOptions{
				dial: func(ctx context.Context, addr string, port int) (net.Conn, error) {
					if n > 1 {
						return nil, errors.New("connection refused")
					}
					return clientConn, nil
				},
				heartbeatEvery:   5 * time.Second,
				heartbeatTimeout: 15 * time.Second,
			})
		})
		session.SetTimeouts(400*time.Millisecond, 800*time.Millisecond)
		session.SetPollInterval(10 * time.Second)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}

		// Close peer socket immediately -> EOF must emit EventLost quickly (no 10 s poll wait).
		_ = serverConn.Close()
		ev := waitEvent(t, events, cast.EventLost, 1500*time.Millisecond)
		if ev.ErrorCode != "renderer_lost" {
			t.Fatalf("lost event = %+v", ev)
		}
		if session.Connected() {
			t.Fatal("session still reports Connected() after EOF")
		}
		if dialCount.Load() != 2 {
			t.Fatalf("expected 1 initial dial + 1 bounded reconnect attempt, got %d", dialCount.Load())
		}
	})
}

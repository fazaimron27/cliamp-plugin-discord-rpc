// Package cliamp subscribes to plugin events over Cliamp's local IPC socket.
package cliamp

// This file is the subscription half of the ipc transport: it completes
// Cliamp's handshake, then streams playback snapshots for as long as the socket
// stays open. The file transport's counterpart, which reads the state document
// instead, is the statewatch package.
//
// Cliamp 3 serves protocol 3 and Cliamp 2.x serves protocol 2. The two differ
// in the subscription method, where the topics travel, and the event time
// field, and a version 2 request is rejected outright by a version 3 server.
// While 2.5 is the released player and 3 is not, one daemon has to work
// against both, so the first attempt speaks 3 and an invalid_version answer
// falls back to 2 once.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/diag"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/playback"
)

// PlaybackTopic is the retained pub/sub topic the plugin publishes playback
// snapshots on. Cliamp builds the plugin.discord-rpc.* namespace from the
// installed plugin's filename rather than from anything the plugin sends, so
// this name cannot be used to impersonate another plugin. The name is the same
// on both protocols.
const PlaybackTopic = "plugin.discord-rpc.playback"

const (
	// protocolThree is the version Cliamp 3 serves. It is tried first because
	// it is the line this daemon is being prepared for, and a version 2 server
	// answers it with the one error that means "try the other protocol".
	protocolThree = 3
	// protocolTwo is the version Cliamp 2.x serves, including the 2.5 release.
	// It stays supported while that line is the released one.
	protocolTwo = 2
)

// subscriptionID identifies this request so a mismatched acknowledgment is
// reported rather than accepted as the answer to a different request.
const subscriptionID = "discord-rpc-subscribe"

// Subscription is one live event stream and the protocol version that carries
// it. The version is reported rather than assumed because the diagnostic names
// it and the event reader needs it to pick the timestamp field.
type Subscription struct {
	States   <-chan playback.State
	Protocol int
}

// subscriptionParams carries the topics on protocol 3, where they live under
// params. Protocol 2 puts them at the top level of the request.
type subscriptionParams struct {
	Topics []string `json:"topics"`
}

type subscriptionRequest struct {
	Version int                 `json:"version"`
	ID      string              `json:"id"`
	Method  string              `json:"method"`
	Params  *subscriptionParams `json:"params,omitempty"`
	Topics  []string            `json:"topics,omitempty"`
}

// rpcError mirrors Cliamp's error object. It is a struct rather than a string
// because both protocols report failures as an object, not a bare message.
type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// response is an answer frame, shared by the subscription acknowledgement and
// the state request. Result and Snapshot are kept raw because only the state
// request reads them, and which one carries the state depends on the protocol:
// version 3 returns the state itself in result, version 2 wraps it in snapshot.
type response struct {
	Version  int             `json:"version"`
	ID       string          `json:"id,omitempty"`
	OK       bool            `json:"ok"`
	Result   json.RawMessage `json:"result,omitempty"`
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
	Error    *rpcError       `json:"error,omitempty"`
}

// event is one frame of the pub/sub stream. The protocols name the event time
// differently and count it in different units: version 2's time is Unix
// seconds, while version 3's time_ms is Unix milliseconds. The reader converts
// both to the ObservedAt seconds the daemon uses everywhere else.
type event struct {
	Event  string          `json:"event"`
	Time   int64           `json:"time"`
	TimeMS int64           `json:"time_ms"`
	Data   json.RawMessage `json:"data"`
}

// invalidVersion reports the one answer that means "try the other protocol":
// the server understood the frame and refused its version. Every other failure
// is a real failure and must not be retried, or a malformed request or a
// broken server would be reported as the wrong protocol.
func (r response) invalidVersion() bool {
	return !r.OK && r.Error != nil && r.Error.Code == "invalid_version"
}

// checkEnvelope validates the parts of an answer frame that every response must
// satisfy whatever it was an answer to: the protocol version, the reply ID when
// the frame carries one, and the rejection branch.
//
// The version is passed in rather than read from a constant because the daemon
// speaks two protocols. It is the version that was negotiated, so an answer
// from the other one is still refused even when it carries ok:true.
//
// It is the one site for a rule the subscription acknowledgment and the state
// request used to spell separately. The subject names the request in the
// message, so a line still says which half of the transport failed.
func (r response) checkEnvelope(id, subject string, version int) error {
	if r.Version != version {
		return fmt.Errorf("Cliamp IPC response version %d, want %d", r.Version, version)
	}
	if r.ID != "" && r.ID != id {
		return fmt.Errorf("Cliamp %s response ID %q, want %q", subject, r.ID, id)
	}
	if !r.OK {
		if r.Error == nil {
			return fmt.Errorf("Cliamp rejected the %s request without an error", subject)
		}
		return fmt.Errorf("Cliamp rejected the %s request: %s: %s", subject, r.Error.Code, r.Error.Message)
	}
	return nil
}

// dial opens the owner-only socket both requests use.
func dial(ctx context.Context, socketPath string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("connect to Cliamp IPC: %w", err)
	}
	return conn, nil
}

// newScanner applies the frame size cap once, so the subscription and the state
// request cannot drift apart on what counts as an oversized answer.
func newScanner(conn net.Conn) *bufio.Scanner {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 128*1024)
	return scanner
}

// writeRequest sends one frame and bounds the wait for its answer. The deadline
// stays set for the following read.
func writeRequest(conn net.Conn, payload any) error {
	request, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Cliamp request: %w", err)
	}
	request = append(request, '\n')
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(request); err != nil {
		return fmt.Errorf("write Cliamp request: %w", err)
	}
	return nil
}

// readReply reads one frame from the connection's scanner. It takes the scanner
// rather than the connection because the subscription keeps using the same one
// for events; a fresh scanner here could discard a frame it had already read
// ahead.
func readReply(scanner *bufio.Scanner) (response, error) {
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return response{}, fmt.Errorf("read Cliamp response: %w", err)
		}
		return response{}, errors.New("Cliamp closed the connection without a response")
	}
	var reply response
	if err := json.Unmarshal(scanner.Bytes(), &reply); err != nil {
		return response{}, fmt.Errorf("decode Cliamp response: %w", err)
	}
	return reply, nil
}

// subscribeAttempt dials and sends one subscription request in the given
// protocol. The connection and scanner are returned on success so the caller
// can keep the same stream; a failed attempt leaves nothing open.
func subscribeAttempt(ctx context.Context, socketPath string, version int) (net.Conn, *bufio.Scanner, response, error) {
	conn, err := dial(ctx, socketPath)
	if err != nil {
		return nil, nil, response{}, err
	}
	fail := func(err error) (net.Conn, *bufio.Scanner, response, error) {
		_ = conn.Close()
		return nil, nil, response{}, err
	}

	request := subscriptionRequest{
		Version: version,
		ID:      subscriptionID,
		Method:  "events.subscribe",
	}
	if version == protocolTwo {
		request.Method = "subscribe"
		request.Topics = []string{PlaybackTopic}
	} else {
		request.Params = &subscriptionParams{Topics: []string{PlaybackTopic}}
	}
	if err := writeRequest(conn, request); err != nil {
		return fail(fmt.Errorf("subscribe to Cliamp events: %w", err))
	}

	scanner := newScanner(conn)
	reply, err := readReply(scanner)
	if err != nil {
		return fail(fmt.Errorf("read Cliamp subscription response: %w", err))
	}
	return conn, scanner, reply, nil
}

// Subscribe connects to Cliamp and returns retained and live playback states,
// along with the protocol version the connection settled on. The channel closes
// when Cliamp exits or the connection fails.
//
// The channel holds one snapshot and drops the oldest to make room, because
// presence needs the newest complete snapshot rather than every intermediate
// transition from a burst of Cliamp events.
//
// A frame that cannot be decoded, and a snapshot that fails validation, are each
// logged and dropped rather than republished. Discord therefore keeps showing
// the last good snapshot, and that log line is the only account of why presence
// stopped tracking.
//
// The line is written through logger, which the caller built with this
// package's name, so it arrives already attributed and no call site here spells
// the prefix itself.
func Subscribe(ctx context.Context, socketPath string, logger diag.Logger) (*Subscription, error) {
	conn, scanner, ack, err := subscribeAttempt(ctx, socketPath, protocolThree)
	if err != nil {
		return nil, err
	}
	version := protocolThree
	if ack.invalidVersion() {
		_ = conn.Close()
		conn, scanner, ack, err = subscribeAttempt(ctx, socketPath, protocolTwo)
		if err != nil {
			return nil, err
		}
		version = protocolTwo
	}
	if err := ack.checkEnvelope(subscriptionID, "subscription", version); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})

	states := make(chan playback.State, 1)
	go func() {
		defer close(states)
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()

		for scanner.Scan() {
			var message event
			if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
				logger.Printf("discarding undecodable frame: %v", err)
				continue
			}
			if message.Event != PlaybackTopic {
				continue
			}
			var state playback.State
			if err := json.Unmarshal(message.Data, &state); err != nil {
				logger.Printf("discarding unreadable %s snapshot: %v", PlaybackTopic, err)
				continue
			}
			if err := state.Validate(); err != nil {
				logger.Printf("discarding invalid %s snapshot: %v", PlaybackTopic, err)
				continue
			}
			state.ObservedAt = message.Time
			if version == protocolThree {
				state.ObservedAt = message.TimeMS / 1000
			}
			select {
			case states <- state:
			default:
				select {
				case <-states:
				default:
				}
				select {
				case states <- state:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return &Subscription{States: states, Protocol: version}, nil
}

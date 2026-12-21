package discord

// This file is the guest-side Discord IPC client. The host carries raw bytes
// through ipc.connect/read/write/close; this client owns Discord's framing,
// handshake, request correlation, ping replies, and reconnect lifecycle.
//
// Every call does one bounded piece of work and returns. The engine drives it
// through timers, so a slow or absent Discord never holds a guest callback past
// Cliamp's hook timeout. Reads are buffered across calls because the host may
// hand back a partial frame.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
)

const (
	connectTimeoutMS = 120
	writeTimeoutMS   = 1000
	readTimeoutMS    = 100
	readChunkSize    = 64 << 10
	dialBatch        = 4
	handshakeTimeout = 2 * time.Second
	requestTimeout   = 2 * time.Second
)

// Host is the slice of Cliamp's local IPC service the client uses. A native
// test implements it in memory; the Wasm adapter calls ipc.* host methods.
type Host interface {
	Connect(path string, timeoutMS int) (id int64, pid int, err error)
	Read(id int64, maxBytes, timeoutMS int) (data []byte, eof bool, err error)
	Write(id int64, data []byte, timeoutMS int) error
	Close(id int64) error
}

// State is the client's connection state.
type State int

const (
	StateDisconnected State = iota
	StateHandshaking
	StateReady
)

// ConnectKind is one step's connection outcome.
type ConnectKind int

const (
	ConnectWorking ConnectKind = iota
	ConnectReady
	ConnectFailed
	ConnectUnsupported
)

// ConnectResult reports what one ConnectStep produced.
type ConnectResult struct {
	Kind ConnectKind
	Err  error
}

// RequestKind is one step's activity request outcome.
type RequestKind int

const (
	RequestWorking RequestKind = iota
	RequestDone
	RequestRejected
	RequestFailed
)

// RequestResult reports what one PumpRequest produced.
type RequestResult struct {
	Kind RequestKind
	Err  error
}

// RejectionError reports that Discord read a SET_ACTIVITY request and refused
// its contents. The connection is still good; reconnecting would only send the
// same refused bytes down a fresh socket.
type RejectionError struct {
	Detail string
}

// Error renders the refusal with Discord's own detail.
func (e *RejectionError) Error() string {
	return "Discord rejected activity: " + e.Detail
}

// frame is the response envelope Discord sends back.
type frame struct {
	Event string          `json:"evt"`
	Nonce string          `json:"nonce"`
	Data  json.RawMessage `json:"data"`
}

type candidatePlatform int

const (
	platformUnsupported candidatePlatform = iota
	platformUnix
	platformWindows
)

// Client maintains one Discord IPC connection across guest callbacks.
type Client struct {
	host  Host
	appID string

	state           State
	platform        candidatePlatform
	candidates      []string
	candidateIndex  int
	current         string
	connID          int64
	pid             int
	readBuf         []byte
	writeBuf        []byte
	handshakeAt     time.Time
	activeNonce     string
	activeStartedAt time.Time
	nonce           uint64

	refusedErr error
	absentErr  error
}

// NewClient returns a client with no connection open. ConnectStep discovers an
// endpoint and completes the handshake.
func NewClient(appID string, host Host) *Client {
	return &Client{appID: appID, host: host}
}

// Connected reports whether the handshake completed and the connection is open.
func (c *Client) Connected() bool { return c.state == StateReady }

// State returns the connection state.
func (c *Client) State() State { return c.state }

// Endpoint returns the socket or pipe path of the current connection attempt,
// or the empty string when none is open.
func (c *Client) Endpoint() string { return c.current }

// Busy reports whether an activity request is awaiting its reply.
func (c *Client) Busy() bool { return c.activeNonce != "" }

// IsUnsupported reports whether err means the host does not provide the ipc.*
// byte-stream capability, so the engine can stop retrying and report the
// missing capability. The test is on capability errors rather than a Cliamp
// version string.
func IsUnsupported(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "unknown host method") ||
		strings.Contains(text, "unknown plugin method") ||
		strings.Contains(text, "ipc permission required") ||
		strings.Contains(text, "permission required")
}

func isWindowsPathError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "on Windows ipc paths must be named pipes")
}

// ConnectStep advances discovery or the handshake by one bounded step.
func (c *Client) ConnectStep(now time.Time) ConnectResult {
	if c.state == StateReady {
		return ConnectResult{Kind: ConnectReady}
	}
	if c.state == StateHandshaking {
		return c.handshakeStep(now)
	}
	return c.dialStep(now)
}

func (c *Client) ensureCandidates() {
	if c.candidates != nil {
		return
	}
	c.platform = platformUnix
	c.candidates = UnixCandidates()
	c.candidateIndex = 0
}

func (c *Client) switchToWindows() {
	c.platform = platformWindows
	c.candidates = WindowsCandidates()
	c.candidateIndex = 0
	c.refusedErr = nil
	c.absentErr = nil
}

func (c *Client) dialStep(now time.Time) ConnectResult {
	c.ensureCandidates()
	tried := 0
	for c.candidateIndex < len(c.candidates) && tried < dialBatch {
		tried++
		path := c.candidates[c.candidateIndex]
		id, pid, err := c.host.Connect(path, connectTimeoutMS)
		if err != nil {
			if IsUnsupported(err) {
				c.state = StateDisconnected
				return ConnectResult{Kind: ConnectUnsupported, Err: err}
			}
			if c.platform == platformUnix && isWindowsPathError(err) {
				c.switchToWindows()
				return ConnectResult{Kind: ConnectWorking}
			}
			if c.absentErr == nil {
				c.absentErr = fmt.Errorf("%s: %w", path, err)
			}
			c.candidateIndex++
			continue
		}
		c.connID = id
		c.pid = pid
		c.current = path
		c.state = StateHandshaking
		c.handshakeAt = now
		c.readBuf = nil
		c.writeBuf = nil
		c.activeNonce = ""
		c.writeBuf = c.mustFrame(opHandshake, map[string]any{"v": 1, "client_id": c.appID})
		return ConnectResult{Kind: ConnectWorking}
	}
	if c.candidateIndex < len(c.candidates) {
		return ConnectResult{Kind: ConnectWorking}
	}
	err := c.connectFailure()
	c.resetAttempt()
	return ConnectResult{Kind: ConnectFailed, Err: err}
}

func (c *Client) connectFailure() error {
	switch {
	case c.refusedErr != nil:
		return fmt.Errorf("Discord IPC unavailable: %w", c.refusedErr)
	case c.absentErr != nil:
		return fmt.Errorf("Discord IPC unavailable: %w", c.absentErr)
	default:
		return errors.New("Discord IPC unavailable: no Discord IPC socket candidates")
	}
}

func (c *Client) resetAttempt() {
	c.state = StateDisconnected
	c.candidateIndex = 0
	c.current = ""
	c.connID = 0
	c.pid = 0
	c.readBuf = nil
	c.writeBuf = nil
	c.activeNonce = ""
	c.activeStartedAt = time.Time{}
	c.handshakeAt = time.Time{}
	c.refusedErr = nil
	c.absentErr = nil
}

func (c *Client) failCandidate(err error) {
	if c.refusedErr == nil {
		c.refusedErr = err
	}
	c.dropConnection()
	c.candidateIndex++
}

func (c *Client) afterCandidateFailure() ConnectResult {
	if c.candidateIndex >= len(c.candidates) {
		err := c.connectFailure()
		c.resetAttempt()
		return ConnectResult{Kind: ConnectFailed, Err: err}
	}
	return ConnectResult{Kind: ConnectWorking}
}

func (c *Client) dropConnection() {
	if c.connID != 0 {
		_ = c.host.Close(c.connID)
	}
	c.connID = 0
	c.readBuf = nil
	c.writeBuf = nil
	c.activeNonce = ""
	c.activeStartedAt = time.Time{}
	c.handshakeAt = time.Time{}
	c.current = ""
	c.state = StateDisconnected
}

// flushWrites sends any queued bytes, such as pong replies or the request
// frame, before the next read.
func (c *Client) flushWrites() error {
	if len(c.writeBuf) == 0 {
		return nil
	}
	if err := c.host.Write(c.connID, c.writeBuf, writeTimeoutMS); err != nil {
		return err
	}
	c.writeBuf = nil
	return nil
}

func (c *Client) handshakeStep(now time.Time) ConnectResult {
	if now.Sub(c.handshakeAt) >= handshakeTimeout {
		c.failCandidate(fmt.Errorf("%s: %w", c.current, errors.New("handshake timed out")))
		return c.afterCandidateFailure()
	}
	if err := c.flushWrites(); err != nil {
		c.failCandidate(fmt.Errorf("%s: %w", c.current, err))
		return c.afterCandidateFailure()
	}
	data, eof, err := c.host.Read(c.connID, readChunkSize, readTimeoutMS)
	if err != nil {
		c.failCandidate(fmt.Errorf("%s: %w", c.current, err))
		return c.afterCandidateFailure()
	}
	if len(data) == 0 {
		if eof {
			c.failCandidate(fmt.Errorf("%s: %w", c.current, io.EOF))
			return c.afterCandidateFailure()
		}
		return ConnectResult{Kind: ConnectWorking}
	}
	frames, err := c.acceptBytes(data)
	if err != nil {
		c.failCandidate(fmt.Errorf("%s: %w", c.current, err))
		return c.afterCandidateFailure()
	}
	ready := false
	for _, raw := range frames {
		switch raw.op {
		case opPing:
			c.queuePong(raw.payload)
		case opClose:
			c.failCandidate(fmt.Errorf("%s: Discord rejected handshake: %s", c.current, raw.payload))
			return c.afterCandidateFailure()
		case opFrame:
			var response frame
			if json.Unmarshal(raw.payload, &response) == nil && response.Event == "READY" {
				ready = true
			}
		}
	}
	if ready {
		if err := c.flushWrites(); err != nil {
			c.failCandidate(fmt.Errorf("%s: %w", c.current, err))
			return c.afterCandidateFailure()
		}
		c.state = StateReady
		c.refusedErr = nil
		c.absentErr = nil
		c.candidateIndex = 0
		return ConnectResult{Kind: ConnectReady}
	}
	if err := c.flushWrites(); err != nil {
		c.failCandidate(fmt.Errorf("%s: %w", c.current, err))
		return c.afterCandidateFailure()
	}
	if eof {
		c.failCandidate(fmt.Errorf("%s: %w", c.current, io.EOF))
		return c.afterCandidateFailure()
	}
	return ConnectResult{Kind: ConnectWorking}
}

func (c *Client) acceptBytes(data []byte) ([]rawFrame, error) {
	next, err := limitBuffer(c.readBuf, data)
	if err != nil {
		return nil, err
	}
	frames, rest, err := takeFrames(next)
	if err != nil {
		return nil, err
	}
	c.readBuf = rest
	return frames, nil
}

func (c *Client) mustFrame(op opcode, value any) []byte {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	frame, err := appendFrame(op, payload)
	if err != nil {
		return nil
	}
	return frame
}

func (c *Client) queuePong(payload []byte) {
	frame, err := appendFrame(opPong, payload)
	if err != nil {
		return
	}
	c.writeBuf = append(c.writeBuf, frame...)
}

// BeginSet starts one SET_ACTIVITY request carrying activity. A nil activity
// asks Discord to clear the card. The caller drives it with PumpRequest.
func (c *Client) BeginSet(now time.Time, activity *presence.Activity) error {
	if c.state != StateReady || c.connID == 0 {
		return errors.New("Discord IPC is not connected")
	}
	if c.activeNonce != "" {
		return errors.New("an activity request is already in flight")
	}
	c.nonce++
	nonce := strconv.FormatUint(c.nonce, 10)
	payload, err := json.Marshal(map[string]any{
		"cmd":   "SET_ACTIVITY",
		"nonce": nonce,
		"args":  map[string]any{"pid": c.pid, "activity": activity},
	})
	if err != nil {
		return err
	}
	frame, err := appendFrame(opFrame, payload)
	if err != nil {
		return err
	}
	c.writeBuf = append(c.writeBuf, frame...)
	c.activeNonce = nonce
	c.activeStartedAt = now
	return nil
}

// PumpRequest sends any queued bytes and performs one bounded read. Every call
// does at most one host read so a slow or flooded peer cannot hold a guest
// callback past Cliamp's hook timeout; the caller schedules the next call.
func (c *Client) PumpRequest(now time.Time) RequestResult {
	if c.activeNonce == "" || c.state != StateReady {
		return RequestResult{Kind: RequestFailed, Err: errors.New("Discord IPC is not connected")}
	}
	if now.Sub(c.activeStartedAt) >= requestTimeout {
		return c.failRequest(errors.New("Discord IPC request timed out"))
	}
	if err := c.flushWrites(); err != nil {
		return c.failRequest(err)
	}
	data, eof, err := c.host.Read(c.connID, readChunkSize, readTimeoutMS)
	if err != nil {
		return c.failRequest(err)
	}
	if len(data) == 0 {
		if eof {
			return c.failRequest(io.EOF)
		}
		return RequestResult{Kind: RequestWorking}
	}
	frames, err := c.acceptBytes(data)
	if err != nil {
		return c.failRequest(err)
	}
	result := RequestResult{Kind: RequestWorking}
	for _, raw := range frames {
		switch raw.op {
		case opPing:
			c.queuePong(raw.payload)
		case opClose:
			return c.failRequest(fmt.Errorf("Discord closed IPC: %s", raw.payload))
		case opFrame:
			var response frame
			if json.Unmarshal(raw.payload, &response) != nil || response.Nonce != c.activeNonce {
				continue
			}
			c.activeNonce = ""
			c.activeStartedAt = time.Time{}
			if response.Event == "ERROR" {
				result = RequestResult{Kind: RequestRejected, Err: &RejectionError{Detail: string(response.Data)}}
			} else {
				result = RequestResult{Kind: RequestDone}
			}
		}
	}
	if err := c.flushWrites(); err != nil {
		return c.failRequest(err)
	}
	if eof {
		return c.failRequest(io.EOF)
	}
	return result
}

func (c *Client) failRequest(err error) RequestResult {
	c.activeNonce = ""
	c.activeStartedAt = time.Time{}
	c.dropConnection()
	return RequestResult{Kind: RequestFailed, Err: err}
}

// AbandonActive forgets an in-flight request so a best-effort clear can be
// sent on quit without waiting for the previous reply.
func (c *Client) AbandonActive() {
	c.activeNonce = ""
	c.activeStartedAt = time.Time{}
	c.writeBuf = nil
}

// Close ends the connection, if any. It is safe to call repeatedly.
func (c *Client) Close() error {
	id := c.connID
	var err error
	if id != 0 {
		err = c.host.Close(id)
	}
	c.resetAttempt()
	return err
}

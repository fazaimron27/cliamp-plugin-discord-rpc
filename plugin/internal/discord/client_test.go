package discord

// This file drives the guest Discord client against an in-memory host and a
// scripted peer. The peer speaks the real wire framing, so tests cover partial
// reads, handshakes, correlation, pings, rejections, and reconnects without a
// socket or a Wasm runtime.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/playback"
	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/presence"
)

type fakeConn struct {
	id       int64
	pid      int
	path     string
	closed   bool
	pending  []byte
	eof      bool
	maxChunk int
	readErr  error
	writeErr error
	writes   [][]byte
	onWrite  func(*fakeConn, []byte) error
}

type fakeHost struct {
	nextID       int64
	conns        map[int64]*fakeConn
	byPath       map[string]*fakeConn
	connectPaths []string
	closed       []int64
	connectHook  func(*fakeHost, string) (int64, int, error)
}

func newFakeHost() *fakeHost {
	return &fakeHost{conns: make(map[int64]*fakeConn), byPath: make(map[string]*fakeConn)}
}

func (h *fakeHost) add(path string, pid int) *fakeConn {
	h.nextID++
	c := &fakeConn{id: h.nextID, pid: pid, path: path}
	h.conns[c.id] = c
	h.byPath[path] = c
	return c
}

func (h *fakeHost) Connect(path string, _ int) (int64, int, error) {
	h.connectPaths = append(h.connectPaths, path)
	if h.connectHook != nil {
		return h.connectHook(h, path)
	}
	c, ok := h.byPath[path]
	if !ok {
		return 0, 0, errors.New("dial " + path + ": no such file or directory")
	}
	return c.id, c.pid, nil
}

func (h *fakeHost) Read(id int64, maxBytes, _ int) ([]byte, bool, error) {
	c := h.conns[id]
	if c == nil {
		return nil, false, errors.New("unknown ipc connection id")
	}
	if len(c.pending) == 0 {
		if c.readErr != nil {
			return nil, false, c.readErr
		}
		return []byte{}, c.eof, nil
	}
	n := len(c.pending)
	if maxBytes > 0 && n > maxBytes {
		n = maxBytes
	}
	if c.maxChunk > 0 && n > c.maxChunk {
		n = c.maxChunk
	}
	data := append([]byte(nil), c.pending[:n]...)
	c.pending = c.pending[n:]
	eof := c.eof && len(c.pending) == 0
	return data, eof, nil
}

func (h *fakeHost) Write(id int64, data []byte, _ int) error {
	c := h.conns[id]
	if c == nil {
		return errors.New("unknown ipc connection id")
	}
	if c.writeErr != nil {
		return c.writeErr
	}
	c.writes = append(c.writes, append([]byte(nil), data...))
	if c.onWrite != nil {
		return c.onWrite(c, data)
	}
	return nil
}

func (h *fakeHost) Close(id int64) error {
	h.closed = append(h.closed, id)
	c, ok := h.conns[id]
	if !ok {
		return errors.New("unknown ipc connection id")
	}
	c.closed = true
	delete(h.conns, id)
	return nil
}

// scriptedPeer answers frames the way Discord does by default. Tests turn off
// autoReady or autoReply, or install onRequest, to script one exchange at a
// time.
type scriptedPeer struct {
	t           *testing.T
	conn        *fakeConn
	buffer      []byte
	handshakes  []map[string]any
	sets        []map[string]any
	pongs       [][]byte
	autoReady   bool
	autoReply   bool
	onHandshake func(*scriptedPeer)
	// onRequest returns true when it handled the request itself. Returning
	// false lets the default success reply run when autoReply is true.
	onRequest func(*scriptedPeer, string, string) bool
}

func newPeer(t *testing.T, conn *fakeConn) *scriptedPeer {
	peer := &scriptedPeer{t: t, conn: conn, autoReady: true, autoReply: true}
	conn.onWrite = peer.receive
	return peer
}

func (p *scriptedPeer) receive(_ *fakeConn, data []byte) error {
	p.buffer = append(p.buffer, data...)
	frames, rest, err := takeFrames(p.buffer)
	if err != nil {
		return err
	}
	p.buffer = rest
	for _, frame := range frames {
		p.handle(frame.op, frame.payload)
	}
	return nil
}

func (p *scriptedPeer) handle(op opcode, payload []byte) {
	switch op {
	case opHandshake:
		var hello map[string]any
		if err := json.Unmarshal(payload, &hello); err != nil {
			p.t.Fatalf("handshake payload: %v", err)
		}
		p.handshakes = append(p.handshakes, hello)
		if p.onHandshake != nil {
			p.onHandshake(p)
		}
		if p.autoReady {
			p.sendJSON(opFrame, map[string]any{"cmd": "DISPATCH", "evt": "READY", "data": map[string]any{"v": 1}})
		}
	case opPong:
		p.pongs = append(p.pongs, append([]byte(nil), payload...))
	case opFrame:
		var request struct {
			Cmd   string          `json:"cmd"`
			Nonce string          `json:"nonce"`
			Args  json.RawMessage `json:"args"`
		}
		if err := json.Unmarshal(payload, &request); err != nil {
			p.t.Fatalf("request payload %q: %v", payload, err)
		}
		var args struct {
			PID      int             `json:"pid"`
			Activity json.RawMessage `json:"activity"`
		}
		if err := json.Unmarshal(request.Args, &args); err != nil {
			p.t.Fatalf("request args %q: %v", request.Args, err)
		}
		p.sets = append(p.sets, map[string]any{
			"cmd": request.Cmd, "nonce": request.Nonce, "pid": float64(args.PID), "activity": args.Activity,
		})
		if p.onRequest != nil && p.onRequest(p, request.Cmd, request.Nonce) {
			return
		}
		if p.autoReply {
			p.sendJSON(opFrame, map[string]any{"cmd": request.Cmd, "nonce": request.Nonce, "data": map[string]any{"name": "Cliamp", "type": 2}})
		}
	}
}

func (p *scriptedPeer) queue(raw []byte) {
	p.conn.pending = append(p.conn.pending, raw...)
}

func (p *scriptedPeer) sendJSON(op opcode, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		p.t.Fatal(err)
	}
	frame, err := appendFrame(op, payload)
	if err != nil {
		p.t.Fatal(err)
	}
	p.queue(frame)
}

func (p *scriptedPeer) sendFrame(op opcode, value any, nonce string) []byte {
	payload, err := json.Marshal(value)
	if err != nil {
		p.t.Fatal(err)
	}
	if nonce != "" {
		var object map[string]any
		if err := json.Unmarshal(payload, &object); err != nil {
			p.t.Fatal(err)
		}
		object["nonce"] = nonce
		payload, err = json.Marshal(object)
		if err != nil {
			p.t.Fatal(err)
		}
	}
	frame, err := appendFrame(op, payload)
	if err != nil {
		p.t.Fatal(err)
	}
	return frame
}

func (p *scriptedPeer) sendPing(value string) {
	frame, err := appendFrame(opPing, []byte(value))
	if err != nil {
		p.t.Fatal(err)
	}
	p.queue(frame)
}

func (p *scriptedPeer) sendClose(value string) {
	frame, err := appendFrame(opClose, []byte(value))
	if err != nil {
		p.t.Fatal(err)
	}
	p.queue(frame)
}

const candidate0 = "$XDG_RUNTIME_DIR/discord-ipc-0"

var testNow = time.Unix(100, 0)

func testActivity() *presence.Activity {
	state := playback.State{Status: "playing", Title: "Track", Artist: "Artist", Duration: 100, Position: 10}
	return presence.Build(state, presence.Options{LargeImage: "cliamp", LargeText: "Cliamp"}, "", presence.Links{}, testNow)
}

func connectReady(t *testing.T, client *Client, now time.Time) ConnectResult {
	t.Helper()
	var result ConnectResult
	for i := 0; i < 1000 && result.Kind == ConnectWorking; i++ {
		result = client.ConnectStep(now)
	}
	return result
}

func readyClient(t *testing.T, host *fakeHost, peer **scriptedPeer) *Client {
	t.Helper()
	conn := host.add(candidate0, 4242)
	*peer = newPeer(t, conn)
	client := NewClient("app-id", host)
	if result := connectReady(t, client, testNow); result.Kind != ConnectReady {
		t.Fatalf("ConnectStep() = %+v, want ready", result)
	}
	return client
}

func TestHandshakeAndSetActivity(t *testing.T) {
	host := newFakeHost()
	var peer *scriptedPeer
	client := readyClient(t, host, &peer)

	if !client.Connected() || client.Endpoint() != candidate0 {
		t.Fatalf("connected = %v, endpoint = %q", client.Connected(), client.Endpoint())
	}
	if len(peer.handshakes) != 1 {
		t.Fatalf("handshakes = %d, want 1", len(peer.handshakes))
	}
	if peer.handshakes[0]["v"] != float64(1) || peer.handshakes[0]["client_id"] != "app-id" {
		t.Fatalf("handshake = %#v", peer.handshakes[0])
	}

	activity := testActivity()
	if err := client.BeginSet(testNow, activity); err != nil {
		t.Fatal(err)
	}
	if result := client.PumpRequest(testNow); result.Kind != RequestDone {
		t.Fatalf("PumpRequest() = %+v, want done", result)
	}
	if len(peer.sets) != 1 {
		t.Fatalf("SET_ACTIVITY count = %d, want 1", len(peer.sets))
	}
	request := peer.sets[0]
	if request["cmd"] != "SET_ACTIVITY" || request["nonce"] == "" {
		t.Fatalf("request = %#v", request)
	}
	if request["pid"] != float64(4242) {
		t.Fatalf("request pid = %v, want the connect pid", request["pid"])
	}
	if !strings.Contains(string(request["activity"].(json.RawMessage)), `"Track"`) {
		t.Fatalf("activity payload = %s", request["activity"])
	}
	if client.Busy() {
		t.Fatal("client still busy after the reply")
	}

	if err := client.BeginSet(testNow, nil); err != nil {
		t.Fatal(err)
	}
	if got := client.PumpRequest(testNow); got.Kind != RequestDone {
		t.Fatalf("clear PumpRequest() = %+v", got)
	}
	if got := string(peer.sets[1]["activity"].(json.RawMessage)); got != "null" {
		t.Fatalf("clear activity = %s, want null", got)
	}
}

func TestHandshakeBuffersPartialFramesAndAnswersPing(t *testing.T) {
	host := newFakeHost()
	conn := host.add(candidate0, 99)
	peer := newPeer(t, conn)
	conn.maxChunk = 3
	peer.onHandshake = func(p *scriptedPeer) { p.sendPing("hello") }
	client := NewClient("app", host)
	if result := connectReady(t, client, testNow); result.Kind != ConnectReady {
		t.Fatalf("ConnectStep() = %+v, want ready after partial reads", result)
	}
	if len(peer.pongs) != 1 || string(peer.pongs[0]) != "hello" {
		t.Fatalf("pongs = %q, want one pong for hello", peer.pongs)
	}
}

func TestRequestPingAndOutOfOrderNonce(t *testing.T) {
	host := newFakeHost()
	var peer *scriptedPeer
	client := readyClient(t, host, &peer)
	peer.autoReply = false
	peer.onRequest = func(p *scriptedPeer, cmd, nonce string) bool {
		p.queue(p.sendFrame(opFrame, map[string]any{"cmd": cmd, "data": map[string]any{"ok": true}}, "999"))
		p.sendPing("p")
		p.queue(p.sendFrame(opFrame, map[string]any{"cmd": cmd, "data": map[string]any{"ok": true}}, nonce))
		return true
	}
	if err := client.BeginSet(testNow, testActivity()); err != nil {
		t.Fatal(err)
	}

	result := client.PumpRequest(testNow)
	if result.Kind != RequestDone {
		t.Fatalf("PumpRequest() = %+v, want done with matching nonce", result)
	}
	if len(peer.pongs) != 1 || string(peer.pongs[0]) != "p" {
		t.Fatalf("pongs = %q, want p", peer.pongs)
	}
	if client.Busy() || !client.Connected() {
		t.Fatalf("busy=%v connected=%v after reply", client.Busy(), client.Connected())
	}
}

func TestRequestWaitingAcrossStepsThenDone(t *testing.T) {
	host := newFakeHost()
	var peer *scriptedPeer
	client := readyClient(t, host, &peer)
	peer.autoReply = false
	if err := client.BeginSet(testNow, testActivity()); err != nil {
		t.Fatal(err)
	}
	if got := client.PumpRequest(testNow); got.Kind != RequestWorking {
		t.Fatalf("silent PumpRequest() = %+v, want working", got)
	}
	if !client.Busy() {
		t.Fatal("client forgot the in-flight request")
	}
	if len(peer.sets) != 1 {
		t.Fatalf("peer saw %d requests, want 1", len(peer.sets))
	}
	nonce := peer.sets[0]["nonce"].(string)
	peer.queue(peer.sendFrame(opFrame, map[string]any{"cmd": "SET_ACTIVITY"}, nonce))
	// One step receives the frame even though the request started long ago.
	if got := client.PumpRequest(testNow.Add(time.Second)); got.Kind != RequestDone {
		t.Fatalf("PumpRequest() = %+v, want done", got)
	}
}

func TestRequestTimeoutClosesConnection(t *testing.T) {
	host := newFakeHost()
	var peer *scriptedPeer
	client := readyClient(t, host, &peer)
	peer.autoReply = false
	if err := client.BeginSet(testNow, testActivity()); err != nil {
		t.Fatal(err)
	}
	if got := client.PumpRequest(testNow.Add(3 * time.Second)); got.Kind != RequestFailed || !strings.Contains(got.Err.Error(), "timed out") {
		t.Fatalf("timed out PumpRequest() = %+v", got)
	}
	if client.Connected() {
		t.Fatal("timeout left the connection open")
	}
	if len(host.closed) != 1 {
		t.Fatalf("host closed ids %v, want the timed-out connection closed", host.closed)
	}
	if got := client.PumpRequest(testNow); got.Kind != RequestFailed {
		t.Fatalf("PumpRequest after timeout = %+v", got)
	}
}

func TestRejectionKeepsConnectionOpen(t *testing.T) {
	host := newFakeHost()
	var peer *scriptedPeer
	client := readyClient(t, host, &peer)
	peer.onRequest = func(p *scriptedPeer, cmd, nonce string) bool {
		p.queue(p.sendFrame(opFrame, map[string]any{
			"cmd": "SET_ACTIVITY", "evt": "ERROR", "data": map[string]any{"message": "bad url"},
		}, nonce))
		return true
	}
	if err := client.BeginSet(testNow, testActivity()); err != nil {
		t.Fatal(err)
	}
	got := client.PumpRequest(testNow)
	if got.Kind != RequestRejected {
		t.Fatalf("PumpRequest() = %+v, want rejected", got)
	}
	var rejection *RejectionError
	if !errors.As(got.Err, &rejection) || !strings.Contains(rejection.Error(), "bad url") {
		t.Fatalf("error = %v, want RejectionError with detail", got.Err)
	}
	if !client.Connected() {
		t.Fatal("rejection closed a good connection")
	}
	if client.Busy() {
		t.Fatal("rejection left the request busy")
	}

	peer.onRequest = nil
	if err := client.BeginSet(testNow, nil); err != nil {
		t.Fatal(err)
	}
	if got := client.PumpRequest(testNow); got.Kind != RequestDone {
		t.Fatalf("second PumpRequest() = %+v, want done on same connection", got)
	}
	if len(host.closed) != 0 {
		t.Fatalf("host closed ids %v during a rejection", host.closed)
	}
}

func TestConnectBatchesCandidatesAndFallsBack(t *testing.T) {
	host := newFakeHost()
	client := NewClient("app", host)
	now := testNow
	result := client.ConnectStep(now)
	if result.Kind != ConnectWorking {
		t.Fatalf("first ConnectStep() = %+v", result)
	}
	if len(host.connectPaths) != dialBatch {
		t.Fatalf("first batch tried %d candidates, want %d", len(host.connectPaths), dialBatch)
	}
	target := UnixCandidates()[dialBatch]
	newPeer(t, host.add(target, 55))
	if result := connectReady(t, client, now); result.Kind != ConnectReady {
		t.Fatalf("ConnectStep() = %+v, want ready", result)
	}
	if client.Endpoint() != target {
		t.Fatalf("endpoint = %q, want %q", client.Endpoint(), target)
	}
}

func TestConnectSwitchesToWindowsPipes(t *testing.T) {
	host := newFakeHost()
	pipePath := WindowsCandidates()[0]
	conn := host.add(pipePath, 12)
	newPeer(t, conn)
	host.connectHook = func(_ *fakeHost, path string) (int64, int, error) {
		if strings.HasPrefix(path, `\\.\pipe\`) {
			return conn.id, conn.pid, nil
		}
		return 0, 0, errors.New(`on Windows ipc paths must be named pipes under \\.\pipe\`)
	}
	client := NewClient("app", host)
	result := connectReady(t, client, testNow)
	if result.Kind != ConnectReady {
		t.Fatalf("ConnectStep() = %+v, want ready on pipe", result)
	}
	if client.Endpoint() != pipePath {
		t.Fatalf("endpoint = %q, want %q", client.Endpoint(), pipePath)
	}
}

func TestHandshakeFailureFallsBackToNextCandidate(t *testing.T) {
	host := newFakeHost()
	first := host.add(UnixCandidates()[0], 1)
	newPeer(t, first).sendClose("nope")
	newPeer(t, host.add(UnixCandidates()[1], 2))
	client := NewClient("app", host)
	if result := connectReady(t, client, testNow); result.Kind != ConnectReady {
		t.Fatalf("ConnectStep() = %+v, want ready on second candidate", result)
	}
	if client.Endpoint() != UnixCandidates()[1] {
		t.Fatalf("endpoint = %q", client.Endpoint())
	}
	if len(host.closed) == 0 || host.closed[0] != first.id {
		t.Fatalf("closed = %v, want first connection closed", host.closed)
	}
}

func TestHandshakeSurvivesPingBeforeReady(t *testing.T) {
	host := newFakeHost()
	conn := host.add(candidate0, 7)
	peer := newPeer(t, conn)
	peer.onHandshake = func(p *scriptedPeer) {
		// A ping that arrives before READY is answered without losing the
		// handshake; the READY frame is queued after it.
		p.sendPing("early")
	}
	client := NewClient("app", host)
	if result := connectReady(t, client, testNow); result.Kind != ConnectReady {
		t.Fatalf("ConnectStep() = %+v, want ready", result)
	}
	if len(peer.pongs) != 1 || string(peer.pongs[0]) != "early" {
		t.Fatalf("pongs = %q, want early", peer.pongs)
	}
}

func TestConnectFailureReportsAbsentAndRefused(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		host := newFakeHost()
		client := NewClient("app", host)
		result := connectReady(t, client, testNow)
		if result.Kind != ConnectFailed {
			t.Fatalf("result = %+v, want failed", result)
		}
		if !strings.Contains(result.Err.Error(), "no such file or directory") {
			t.Fatalf("error = %v", result.Err)
		}
		if len(host.connectPaths) != len(UnixCandidates()) {
			t.Fatalf("tried %d candidates, want all %d", len(host.connectPaths), len(UnixCandidates()))
		}
	})
	t.Run("refused beats absent", func(t *testing.T) {
		host := newFakeHost()
		newPeer(t, host.add(UnixCandidates()[0], 1)).sendClose("refused")
		client := NewClient("app", host)
		result := connectReady(t, client, testNow)
		if result.Kind != ConnectFailed {
			t.Fatalf("result = %+v, want failed", result)
		}
		if !strings.Contains(result.Err.Error(), "refused") {
			t.Fatalf("error = %v, want refused reason", result.Err)
		}
	})
}

func TestConnectUnsupported(t *testing.T) {
	cases := []error{
		errors.New(`unknown host method "ipc.connect"`),
		errors.New("control permission required"),
		errors.New("ipc:<pattern> permission required"),
		errors.New("unknown plugin method"),
	}
	for _, err := range cases {
		host := newFakeHost()
		host.connectHook = func(*fakeHost, string) (int64, int, error) { return 0, 0, err }
		client := NewClient("app", host)
		result := client.ConnectStep(testNow)
		if result.Kind != ConnectUnsupported {
			t.Errorf("ConnectStep() for %q = %+v, want unsupported", err, result)
		}
		if !IsUnsupported(err) {
			t.Errorf("IsUnsupported(%q) = false", err)
		}
	}
	if IsUnsupported(nil) {
		t.Error("IsUnsupported(nil) = true")
	}
	if IsUnsupported(errors.New("no such file")) {
		t.Error("IsUnsupported(absent) = true")
	}
}

func TestRequestCloseAndEOFInvalidateConnection(t *testing.T) {
	for _, testCase := range []struct {
		name string
		set  func(*scriptedPeer)
	}{
		{"close frame", func(p *scriptedPeer) {
			p.onRequest = func(p *scriptedPeer, _, nonce string) bool {
				frame, _ := appendFrame(opClose, []byte("bye"))
				p.queue(frame)
				return true
			}
		}},
		{"eof", func(p *scriptedPeer) { p.conn.eof = true }},
		{"read error", func(p *scriptedPeer) { p.conn.readErr = errors.New("broken pipe") }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			host := newFakeHost()
			var peer *scriptedPeer
			client := readyClient(t, host, &peer)
			peer.autoReply = false
			testCase.set(peer)
			if err := client.BeginSet(testNow, testActivity()); err != nil {
				t.Fatal(err)
			}
			got := client.PumpRequest(testNow)
			if got.Kind != RequestFailed {
				t.Fatalf("PumpRequest() = %+v, want failed", got)
			}
			if client.Connected() {
				t.Fatal("failed request left connection open")
			}
			if len(host.closed) != 1 {
				t.Fatalf("closed = %v, want the connection closed once", host.closed)
			}
		})
	}
}

func TestCloseIsIdempotentAndAbandonAllowsNewSet(t *testing.T) {
	host := newFakeHost()
	var peer *scriptedPeer
	client := readyClient(t, host, &peer)
	peer.autoReply = false
	if err := client.BeginSet(testNow, testActivity()); err != nil {
		t.Fatal(err)
	}
	if err := client.BeginSet(testNow, nil); err == nil {
		t.Fatal("BeginSet accepted a second request while busy")
	}
	client.AbandonActive()
	if client.Busy() {
		t.Fatal("AbandonActive left client busy")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if client.Connected() || client.Endpoint() != "" {
		t.Fatalf("Close left connected=%v endpoint=%q", client.Connected(), client.Endpoint())
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second Close() = %v", err)
	}
	if got := client.PumpRequest(testNow); got.Kind != RequestFailed {
		t.Fatalf("PumpRequest after close = %+v", got)
	}
	if err := client.BeginSet(testNow, nil); err == nil {
		t.Fatal("BeginSet on closed client succeeded")
	}
}

func TestReadEOFIsReturnedInHandshake(t *testing.T) {
	host := newFakeHost()
	first := host.add(UnixCandidates()[0], 1)
	first.eof = true
	newPeer(t, host.add(UnixCandidates()[1], 2))
	client := NewClient("app", host)
	if result := connectReady(t, client, testNow); result.Kind != ConnectReady {
		t.Fatalf("result = %+v, want fallback after EOF", result)
	}
	if client.Endpoint() != UnixCandidates()[1] {
		t.Fatalf("endpoint = %q, want second candidate", client.Endpoint())
	}
}

func TestHandshakeTimeoutFailsCandidate(t *testing.T) {
	host := newFakeHost()
	conn := host.add(candidate0, 1)
	peer := newPeer(t, conn)
	peer.autoReady = false
	client := NewClient("app", host)
	if result := client.ConnectStep(testNow); result.Kind != ConnectWorking {
		t.Fatalf("dial = %+v, want working", result)
	}
	result := client.ConnectStep(testNow.Add(handshakeTimeout))
	if result.Kind == ConnectReady {
		t.Fatal("handshake without READY reported ready")
	}
	if len(host.closed) == 0 || host.closed[0] != conn.id {
		t.Fatalf("closed = %v, want timed-out connection closed", host.closed)
	}
}

func TestFrameCodecBounds(t *testing.T) {
	valid, err := appendFrame(opFrame, []byte("hi"))
	if err != nil {
		t.Fatal(err)
	}
	frames, rest, err := takeFrames(append(append([]byte(nil), valid...), valid[:3]...))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 || string(frames[0].payload) != "hi" || len(rest) != 3 {
		t.Fatalf("frames=%v rest=%d", frames, len(rest))
	}
	header := make([]byte, frameHeader)
	binary.LittleEndian.PutUint32(header[:4], uint32(opFrame))
	binary.LittleEndian.PutUint32(header[4:8], maxFrameSize+1)
	if _, _, err := takeFrames(header); err == nil {
		t.Fatal("oversized frame header accepted")
	}
	if _, err := appendFrame(opFrame, make([]byte, maxFrameSize+1)); err == nil {
		t.Fatal("oversized payload frame accepted")
	}
	if _, err := limitBuffer(make([]byte, 2*(frameHeader+maxFrameSize)), make([]byte, 1)); err == nil {
		t.Fatal("oversized buffer accepted")
	}
}

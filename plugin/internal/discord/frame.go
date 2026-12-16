// Package discord implements Discord RPC over Cliamp's local IPC service.
//
// The host carries raw bytes; this package owns the Discord framing, handshake,
// request correlation, ping/pong replies, and reconnect lifecycle. Every host
// operation is bounded so one guest callback stays well inside Cliamp's hook
// timeout, and partial reads are buffered across callbacks.
package discord

// This file holds the wire frame codec and the bounds that keep a corrupt
// header from turning into an unbounded allocation or a stalled callback.

import (
	"encoding/binary"
	"errors"
)

type opcode uint32

const (
	opHandshake opcode = 0
	opFrame     opcode = 1
	opClose     opcode = 2
	opPing      opcode = 3
	opPong      opcode = 4

	maxFrameSize = 1 << 20
	frameHeader  = 8
)

type rawFrame struct {
	op      opcode
	payload []byte
}

// appendFrame encodes one Discord IPC frame.
func appendFrame(op opcode, payload []byte) ([]byte, error) {
	if len(payload) > maxFrameSize {
		return nil, errors.New("Discord IPC frame too large")
	}
	frame := make([]byte, frameHeader+len(payload))
	binary.LittleEndian.PutUint32(frame[:4], uint32(op))
	binary.LittleEndian.PutUint32(frame[4:8], uint32(len(payload)))
	copy(frame[frameHeader:], payload)
	return frame, nil
}

// takeFrames consumes every complete frame in buffer and returns what remains.
// A header whose length exceeds maxFrameSize is refused as soon as the header
// is complete, before the payload could be buffered.
func takeFrames(buffer []byte) ([]rawFrame, []byte, error) {
	var frames []rawFrame
	for len(buffer) >= frameHeader {
		op := opcode(binary.LittleEndian.Uint32(buffer[:4]))
		length := int(binary.LittleEndian.Uint32(buffer[4:8]))
		if length > maxFrameSize {
			return nil, nil, errors.New("Discord IPC frame too large")
		}
		total := frameHeader + length
		if len(buffer) < total {
			break
		}
		payload := make([]byte, length)
		copy(payload, buffer[frameHeader:total])
		frames = append(frames, rawFrame{op: op, payload: payload})
		buffer = buffer[total:]
	}
	if len(buffer) == 0 {
		return frames, nil, nil
	}
	remaining := make([]byte, len(buffer))
	copy(remaining, buffer)
	return frames, remaining, nil
}

// limitBuffer appends data while holding the buffered bytes to roughly one
// frame header plus one payload plus one read chunk; takeFrames has already
// bounded each complete frame before it is consumed.
func limitBuffer(buffer, data []byte) ([]byte, error) {
	if len(buffer)+len(data) > 2*(frameHeader+maxFrameSize) {
		return nil, errors.New("Discord IPC frame too large")
	}
	return append(buffer, data...), nil
}

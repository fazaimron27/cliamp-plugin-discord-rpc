package playback_test

// This file holds the committed WebAssembly artifact to the manifest the
// source declares. Cliamp reads the `cliamp` custom section before it runs the
// guest, so a stale artifact is installed as whatever it says there, not as
// what plugin/plugin.json says now.

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/daemon/internal/version"
)

// wasmManifest reads the JSON from the named custom section of a WASM module.
// It understands just the section framing Cliamp's packer writes, which is all
// this test needs and all the artifact has to satisfy.
func wasmManifest(t *testing.T, module []byte, want string) []byte {
	t.Helper()
	if len(module) < 8 || string(module[:8]) != "\x00asm\x01\x00\x00\x00" {
		t.Fatal("discord-rpc.wasm is not a WebAssembly module")
	}
	for rest := module[8:]; len(rest) > 0; {
		kind := rest[0]
		size, n := binary.Uvarint(rest[1:])
		if n <= 0 || size > uint64(len(rest)-n-1) {
			t.Fatal("discord-rpc.wasm has a malformed section header")
		}
		body := rest[n+1:][:size]
		rest = rest[n+1:][size:]
		if kind != 0 {
			continue
		}
		length, start := binary.Uvarint(body)
		if start <= 0 || length > uint64(len(body)-start) {
			t.Fatal("discord-rpc.wasm has a malformed custom section")
		}
		if string(body[start:][:length]) == want {
			return body[start+int(length):]
		}
	}
	t.Fatalf("discord-rpc.wasm has no %q custom section", want)
	return nil
}

// The artifact is built from plugin/, so its ID, release, ABI, events, and
// permissions have to match the source manifest. A rebuilt source with an old
// wasm would otherwise install under one contract and report another.
func TestWasmArtifactMatchesTheManifest(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "discord-rpc.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 8<<20 {
		t.Fatalf("discord-rpc.wasm is %d bytes, larger than the 8 MiB plugin limit", len(data))
	}

	source, err := os.ReadFile(filepath.Join("..", "..", "..", "plugin", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		ABI         int      `json:"abi"`
		ID          string   `json:"id"`
		Version     string   `json:"version"`
		Events      []string `json:"events"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(source, &want); err != nil {
		t.Fatal(err)
	}

	var got struct {
		ABI         int      `json:"abi"`
		ID          string   `json:"id"`
		Version     string   `json:"version"`
		Events      []string `json:"events"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(wasmManifest(t, data, "cliamp"), &got); err != nil {
		t.Fatal(err)
	}

	if got.ABI != want.ABI || got.ID != want.ID || got.Version != want.Version {
		t.Errorf("artifact manifest = ABI %d, ID %q, version %q; source declares ABI %d, ID %q, version %q",
			got.ABI, got.ID, got.Version, want.ABI, want.ID, want.Version)
	}
	if got.Version != version.Number {
		t.Errorf("artifact version = %q, want the release constant %q", got.Version, version.Number)
	}
	if got.ID != "discord-rpc" {
		t.Errorf("artifact ID = %q, want discord-rpc", got.ID)
	}
	// The artifact may lag the source between releases, since it is rebuilt only
	// in the release commit, so a subset is allowed. It may never request a
	// permission the source manifest does not declare: that is privilege the
	// reviewed manifest never granted.
	for _, permission := range got.Permissions {
		if !contains(want.Permissions, permission) {
			t.Errorf("artifact requests %q, which the source manifest does not declare", permission)
		}
	}
	if !sameSet(got.Events, want.Events) {
		t.Errorf("artifact subscribes to %v, source declares %v", got.Events, want.Events)
	}
	for _, event := range []string{"app.start", "track.change", "playback.state", "player.seek", "app.quit"} {
		if !contains(got.Events, event) {
			t.Errorf("artifact does not subscribe to %q", event)
		}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sameSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	sortedLeft := append([]string(nil), left...)
	sortedRight := append([]string(nil), right...)
	sort.Strings(sortedLeft)
	sort.Strings(sortedRight)
	return reflect.DeepEqual(sortedLeft, sortedRight)
}

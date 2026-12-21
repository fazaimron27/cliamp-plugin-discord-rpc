package engine

// This file holds Discord connection gating and outcome handling: when to
// connect, how handshake and request results update the lifecycle, and how
// failures schedule the next attempt.

import (
	"time"

	"github.com/fazaimron27/cliamp-plugin-discord-rpc/plugin/internal/discord"
)

func (e *Engine) shouldConnect() bool {
	if !e.triedDiscord {
		return false
	}
	if e.hidden {
		return e.hasPublishedCard()
	}
	return true
}

func (e *Engine) handleConnect(now time.Time, result discord.ConnectResult) {
	switch result.Kind {
	case discord.ConnectWorking:
		return
	case discord.ConnectReady:
		e.unreachable.clear()
		e.reconnectDelay = dialRetryInitial
		e.connectDue = time.Time{}
		e.publishedKey = ""
		e.publishedAt = time.Time{}
		e.host.Log("info", "connected to Discord at "+e.client.Endpoint())
	case discord.ConnectFailed:
		if e.unreachable.first("discord unreachable") {
			e.host.Log("error", "connect to Discord: "+result.Err.Error())
		}
		e.call(PublishResult{Err: result.Err, State: e.state, HaveState: e.haveState})
		e.publishedKey = ""
		e.publishedAt = time.Time{}
		e.connectDue = now.Add(e.reconnectDelay)
		e.reconnectDelay = min(2*e.reconnectDelay, dialRetryMax)
	case discord.ConnectUnsupported:
		e.unsupported = true
		e.cancelTimer()
		e.host.Log("error", "local IPC unavailable; Cliamp v3.1.0 or newer with plugin local IPC support is required: "+result.Err.Error())
	}
}

func (e *Engine) handleRequest(now time.Time, result discord.RequestResult) {
	switch result.Kind {
	case discord.RequestWorking:
		return
	case discord.RequestDone:
		key := e.activeKey
		done := e.clearActive()
		e.publishedKey = key
		e.publishedAt = now
		e.rejectedKey = ""
		e.rejections.accepted()
		if key == "clear" && e.hidden {
			_ = e.client.Close()
		}
		e.call(done)
	case discord.RequestRejected:
		key := e.activeKey
		rejected := e.clearActive()
		rejected.Err = result.Err
		e.rejectedKey = key
		e.rejectedAt = now
		if e.rejections.observe(result.Err) {
			e.host.Log("error", "update Discord presence: "+result.Err.Error())
		}
		e.call(rejected)
	case discord.RequestFailed:
		failed := e.clearActive()
		failed.Err = result.Err
		e.failConnection(now, result.Err, failed)
	}
}

func (e *Engine) failConnection(now time.Time, err error, result PublishResult) {
	e.host.Log("error", "update Discord presence: "+err.Error())
	e.call(result)
	_ = e.client.Close()
	e.publishedKey = ""
	e.publishedAt = time.Time{}
	e.connectDue = now.Add(e.reconnectDelay)
	e.reconnectDelay = min(2*e.reconnectDelay, dialRetryMax)
}

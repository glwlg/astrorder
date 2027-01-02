package hermes

import (
	"fmt"
	"log"
	"strings"
)

const (
	maxCoalescedDeltaFrames = 64
	maxCoalescedDeltaBytes  = 16 * 1024
)

// isHandledGatewayEvent reports whether handleGatewayEvent acts on params.
// Filtering unhandled global/reasoning gateway broadcasts before enqueueing
// prevents unrelated frames from saturating the bounded projection queue.
func isHandledGatewayEvent(params map[string]any) bool {
	eventType, _ := params["type"].(string)
	if eventType == "" {
		return false
	}
	if strings.HasPrefix(eventType, "hermes.") {
		return true
	}
	switch eventType {
	case "gateway.ready",
		"message.start", "message.delta", "message.complete",
		"approval.request", "approval.settled",
		"tool.start", "tool.complete", "session.usage", "session.control.update", "todo.updated",
		"subagent.spawn_requested", "subagent.start", "subagent.progress",
		"subagent.thinking", "subagent.tool", "subagent.complete":
		return true
	default:
		return false
	}
}

// queueEvent preserves native notification order without putting projection IO
// on the RPC response reader. Overflow fails the transport, never drops frames.
func (a *Adapter) queueEvent(msg *rpcMessage) bool {
	a.mu.RLock()
	queue, stop := a.eventQueue, a.eventStop
	a.mu.RUnlock()
	return a.queueEventTo(msg, queue, stop)
}

func (a *Adapter) queueEventTo(msg *rpcMessage, queue chan *rpcMessage, stop chan struct{}) bool {
	select {
	case <-stop:
		return false
	case queue <- msg:
		return true
	default:
		a.mu.RLock()
		stdin, cmd, sshSess, canonicalSock := a.stdin, a.cmd, a.sshSession, a.canonicalSocket
		agentID := a.config.AgentID
		a.mu.RUnlock()
		overflowErr := fmt.Errorf("hermes event queue overflow (cap=%d)", cap(queue))
		log.Printf("hermes: event queue overflow (cap=%d) agent=%s; failing transport", cap(queue), agentID)
		a.failTransportWithReason(sshSess, "queue_overflow", overflowErr)
		if stdin != nil {
			_ = stdin.Close()
		}
		if canonicalSock != nil {
			_ = canonicalSock.Close()
		}
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if sshSess != nil {
			go func() { _ = sshSess.Close() }()
		}
		return false
	}
}

func extractMessageDelta(msg *rpcMessage) (sessionID, text string, ok bool) {
	if msg == nil || msg.Method != "event" || msg.Params == nil {
		return "", "", false
	}
	if eventType, _ := msg.Params["type"].(string); eventType != "message.delta" {
		return "", "", false
	}
	sid, _ := msg.Params["session_id"].(string)
	if sid == "" {
		return "", "", false
	}
	data, _ := msg.Params["payload"].(map[string]any)
	delta, _ := data["text"].(string)
	if delta == "" {
		return "", "", false
	}
	return sid, delta, true
}

func (a *Adapter) dispatchEvents(queue chan *rpcMessage, stop, done chan struct{}) {
	defer func() {
		a.flushTerminalErrors()
		a.closeEventDone(done)
	}()
	var peeked *rpcMessage
	for {
		var msg *rpcMessage
		if peeked != nil {
			select {
			case <-stop:
				return
			default:
				msg = peeked
				peeked = nil
			}
		} else {
			select {
			case <-stop:
				return
			case msg = <-queue:
			}
		}
		if msg == nil {
			continue
		}
		if msg.Method != "event" {
			a.handleServerRequest(msg)
			continue
		}
		params := msg.Params
		if sid, firstDelta, ok := extractMessageDelta(msg); ok {
			var sb strings.Builder
			sb.WriteString(firstDelta)
			merged := 1
		coalesce:
			for merged < maxCoalescedDeltaFrames && sb.Len() < maxCoalescedDeltaBytes {
				select {
				case <-stop:
					return
				case next := <-queue:
					nextSID, nextDelta, nextOK := extractMessageDelta(next)
					if nextOK && nextSID == sid {
						sb.WriteString(nextDelta)
						merged++
						continue
					}
					peeked = next
					break coalesce
				default:
					break coalesce
				}
			}
			if merged > 1 {
				copiedParams := make(map[string]any, len(params))
				for k, v := range params {
					copiedParams[k] = v
				}
				origPayload, _ := params["payload"].(map[string]any)
				copiedPayload := make(map[string]any, len(origPayload))
				for k, v := range origPayload {
					copiedPayload[k] = v
				}
				copiedPayload["text"] = sb.String()
				copiedParams["payload"] = copiedPayload
				params = copiedParams
			}
		}
		a.handleGatewayEvent(params)
	}
}

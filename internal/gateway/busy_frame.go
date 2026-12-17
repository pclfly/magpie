package gateway

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

// A relay that fails a moment after it began answering says so in an error
// frame of its own, which a relayed stream hands to the agent as it came:
// modelsell's "Upstream service is temporarily unavailable, please retry
// later (request id: …)" after a minute of text. Nothing of the reply can
// be asked again once the agent has had some of it, so the frame is all the
// agent has to go on, and an agent that judges an error by its words ends
// its turn on it, though the same words said before anything was sent were
// asked again (saysPassing's #2372, for the errors magpie itself writes
// into a stream).
//
// busyFrameTidy says of the upstream's own frame what magpie says of its
// own: the message of a failure a moment may clear, told as one the agent
// may ask again. Every other line goes as it came, and so does an error
// the agent shouldn't ask again (an allowance spent, a conversation too
// long, the request's own fault).
type busyFrameTidy struct {
	held []byte // an error event's lines, until the blank line that ends it
	in   bool
}

// lines takes the complete lines of a chunk (each ending in a newline) and
// gives back those that go to the client now. An error event is held until
// it ends, for its message to be read; a chunk with no "error" in it, and
// no event held, goes as it came without being taken apart.
func (t *busyFrameTidy) lines(b []byte) []byte {
	if !t.in && !bytes.Contains(b, []byte("error")) {
		return b
	}
	var out []byte
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			// what the caller had no newline for: kept in its place, after
			// an event still held
			if t.in {
				t.held = append(t.held, b...)
			} else {
				out = append(out, b...)
			}
			break
		}
		line := b[:i+1]
		b = b[i+1:]
		switch {
		case t.in:
			t.held = append(t.held, line...)
			if len(bytes.TrimSpace(line)) == 0 {
				out = append(out, t.done()...)
			}
		case errorFrameLine(line):
			t.in, t.held = true, append(t.held[:0], line...)
		default:
			out = append(out, line...)
		}
	}
	return out
}

// flush gives back an error event the stream ended without a blank line
// after, as it came or as it is said.
func (t *busyFrameTidy) flush() []byte {
	if !t.in {
		return nil
	}
	return t.done()
}

// done ends the held event.
func (t *busyFrameTidy) done() []byte {
	ev := t.held
	t.held, t.in = nil, false
	return saidFrame(ev)
}

// errorFrameLine says whether a line begins an event that is an error: an
// event named error, or a data line whose JSON carries an error message.
func errorFrameLine(line []byte) bool {
	l := bytes.TrimSpace(line)
	if name, ok := bytes.CutPrefix(l, []byte("event:")); ok {
		return string(bytes.TrimSpace(name)) == "error"
	}
	data, ok := bytes.CutPrefix(l, []byte("data:"))
	if !ok {
		return false
	}
	_, msg := frameError(gjson.ParseBytes(bytes.TrimSpace(data)))
	return msg != ""
}

// frameError is where an error event's message sits and what it says: a
// Chat, Gemini or Anthropic frame's error object, an error that is a
// string, a Responses response.failed's. The path is "" for an event that
// is none of them.
func frameError(d gjson.Result) (string, string) {
	switch {
	case d.Get("error.message").Type == gjson.String:
		return "error.message", d.Get("error.message").String()
	case d.Get("error").Type == gjson.String:
		return "error", d.Get("error").String()
	case d.Get("response.error.message").Type == gjson.String:
		return "response.error.message", d.Get("response.error.message").String()
	}
	return "", ""
}

// saidFrame is an error event as the agent is told it: as it came, or with
// its message told as one a moment may clear.
func saidFrame(ev []byte) []byte {
	var out []byte
	for len(ev) > 0 {
		i := bytes.IndexByte(ev, '\n')
		if i < 0 {
			out = append(out, ev...)
			break
		}
		line := ev[:i+1]
		ev = ev[i+1:]
		data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			out = append(out, line...)
			continue
		}
		payload := bytes.TrimSpace(data)
		path, msg := frameError(gjson.ParseBytes(payload))
		if path == "" {
			out = append(out, line...)
			continue
		}
		said := retrySaid(payload, msg)
		raw := gjson.GetBytes(payload, path).Raw
		at := bytes.Index(payload, []byte(raw))
		saidRaw, err := json.Marshal(said)
		start := bytes.Index(line, payload)
		if said == msg || raw == "" || at < 0 || err != nil || start < 0 {
			out = append(out, line...)
			continue
		}
		// the line as it came, its message's own JSON string in place of
		// the one it had
		fixed := make([]byte, 0, len(line)+len(saidRaw)-len(raw))
		fixed = append(fixed, line[:start]...)
		fixed = append(fixed, payload[:at]...)
		fixed = append(fixed, saidRaw...)
		fixed = append(fixed, payload[at+len(raw):]...)
		fixed = append(fixed, line[start+len(payload):]...)
		out = append(out, fixed...)
	}
	return out
}

// retrySaid is what magpie says of an error frame's message: the status
// the frame stands for (the one it names for itself, else the one its words
// do), and the message as saysBusy and saysPassing tell a failure a moment
// may clear. The message itself when the failure isn't one.
func retrySaid(payload []byte, msg string) string {
	if _, refused := policyRefusal(payload); refused {
		return msg
	}
	status := namedEventStatus(string(payload))
	if status == 0 {
		status = streamStatus(msg)
	}
	return saidRetry(status, msg)
}

// saidRetry is msg as the agent is told a failure of status: as saysBusy
// and saysPassing say a failure a moment may clear, and as it came when it
// isn't one (an allowance spent, a conversation too long, the request's own
// fault). A status of 0 is the one its words stand for.
func saidRetry(status int, msg string) string {
	if status == 0 {
		status = streamStatus(msg)
	}
	busySaid := saysBusy(status, msg)
	if busySaid == msg && !busy(status, []byte(msg)) {
		return msg
	}
	return saysPassing(status, busySaid)
}

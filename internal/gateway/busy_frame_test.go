package gateway

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A relay that fails a moment after it began answering says so in an error
// frame of its own, which a relayed stream hands to the agent as it came:
// modelsell's "Upstream service is temporarily unavailable, please retry
// later (request id: …)" after a minute of text. Nothing of the reply can
// be asked again once the agent has had some of it, and an agent that
// judges an error by its words ends its turn on that frame, though the same
// words said before anything was sent were asked again. The frame reaches
// the agent with magpie's words for a failure a moment may clear; a frame
// it shouldn't ask again, a stream with no error frame and a provider whose
// errors the user leaves to the client go as they came.
func TestRelayErrorFrameSaysItPasses(t *testing.T) {
	const relay = "Upstream service is temporarily unavailable, please retry later (request id: 202612100601040502553468268d9d6RYHZbhmg)"
	const said = relay + " (502: you can retry your request)"
	const spent = "You exceeded your current quota, please check your plan and billing details."
	const chunk = `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"}}]}`
	const words = `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"an error in the text"},"finish_reason":"stop"}]}`
	frame := func(msg, typ string) string {
		return `data: {"error":{"message":` + strconv.Quote(msg) + `,"type":"` + typ + `"}}`
	}
	for _, c := range []struct {
		name, reply, want string
		pass              bool
	}{
		{"a relay busy for a moment", sse(chunk, frame(relay, "upstream_error")), sse(chunk, frame(said, "upstream_error")), false},
		{"an allowance spent", sse(chunk, frame(spent, "insufficient_quota")), sse(chunk, frame(spent, "insufficient_quota")), false},
		{"a safety refusal", sse(chunk, frame(highRiskRefusal, "")), sse(chunk, frame(highRiskRefusal, "")), false},
		{"a relay safety refusal", sse(chunk, frame(highRiskRefusalZH, "")), sse(chunk, frame(highRiskRefusalZH, "")), false},
		{"a coded safety refusal", sse(chunk, frame("Request was rejected (code: content_filter)", "")), sse(chunk, frame("Request was rejected (code: content_filter)", "")), false},
		{"no error frame", sse(chunk, words, "data: [DONE]"), sse(chunk, words, "data: [DONE]"), false},
		{"an error frame the stream ends inside", sse(chunk) + frame(relay, "upstream_error") + "\n", sse(chunk) + frame(said, "upstream_error") + "\n", false},
		{"errors the client is left to", sse(chunk, frame(relay, "upstream_error")), sse(chunk, frame(relay, "upstream_error")), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			setup(t, provider.Chat, &fake{reply: c.reply})
			if c.pass {
				p, err := provider.Find("fake")
				if err != nil {
					t.Fatal(err)
				}
				p.PassErrors = true
				if err := provider.Save(*p); err != nil {
					t.Fatal(err)
				}
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"fake/m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
			New().Handler().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}
			if got := rec.Body.String(); got != c.want {
				t.Errorf("the agent got\n%q\nwant\n%q", got, c.want)
			}
		})
	}
	// the same relay's frame in a translated stream (a Messages client on a
	// Chat provider), which the encoder writes in the client's own shape
	t.Run("translated to Messages", func(t *testing.T) {
		fresh(t)
		setup(t, provider.Chat, &fake{reply: sse(chunk, frame(relay, "upstream_error"))})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"fake/m1","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`))
		New().Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if body := rec.Body.String(); !strings.Contains(body, "event: error") || !strings.Contains(body, said) {
			t.Errorf("the translated stream's error doesn't say it passes: %s", body)
		}
	})
}

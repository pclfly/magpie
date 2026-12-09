package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// ZCode asks a Chat request for its effort twice: reasoning_effort and
// OpenRouter's reasoning object, beside thinking and enable_thinking. A
// relay takes the object or leaves it; Google's own Chat endpoint reads
// the body as protobuf and turns the whole request away over a field it
// doesn't know: 400 "Invalid JSON payload received. Unknown name
// \"reasoning\": Cannot find field." (google/models/gemini-4-neon). The
// object goes to Google and to a proxy in front of it; the effort stays
// as reasoning_effort, and a relay that may read the object keeps it.
func TestGoogleChatTakesNoReasoningObject(t *testing.T) {
	fresh(t)
	for _, p := range []provider.Provider{
		{ID: "google", Name: "Google", Key: "k", Chat: "https://generativelanguage.googleapis.com/v1beta/openai", Models: []string{"models/gemini-4-neon"}},
		{ID: "local", Name: "Local", Key: "k", Chat: "http://127.0.0.1:8080/v1", Models: []string{"gemini-4-neon"}},
		{ID: "relay", Name: "Relay", Key: "k", Chat: "https://relay.test/v1", Models: []string{"gemini-4-neon"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	var sent []byte
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		sent, _ = io.ReadAll(r.Body)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))}, nil
	})}
	ask := `{"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"max",` +
		`"reasoning":{"effort":"max"},"thinking":{"type":"enabled"},"enable_thinking":true,"max_completion_tokens":64}`
	for _, x := range []struct {
		model string
		keep  bool
	}{
		{"google/models/gemini-4-neon", false},
		{"local/gemini-4-neon", false},
		{"relay/gemini-4-neon", true},
	} {
		sent = nil
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+x.model+`",`+ask[1:])))
		if sent == nil {
			t.Fatalf("%s: nothing sent upstream: %d %s", x.model, rec.Code, rec.Body.String())
		}
		if got := gjson.GetBytes(sent, "reasoning").Exists(); got != x.keep {
			t.Errorf("%s: reasoning object sent %v, want %v: %s", x.model, got, x.keep, sent)
		}
		if !gjson.GetBytes(sent, "reasoning_effort").Exists() {
			t.Errorf("%s: reasoning_effort lost: %s", x.model, sent)
		}
		if !gjson.GetBytes(sent, "thinking").Exists() || !gjson.GetBytes(sent, "enable_thinking").Exists() {
			t.Errorf("%s: the client's other fields changed: %s", x.model, sent)
		}
		if !strings.Contains(string(sent), `"role":"user"`) {
			t.Errorf("%s: the conversation changed: %s", x.model, sent)
		}
	}
}

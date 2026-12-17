package gateway

import (
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// googleChatReasoning drops an OpenRouter-style field from Google's protobuf
// Chat endpoint and local proxies serving it. Other relays keep their field.
func googleChatReasoning(p provider.Provider, to provider.Protocol, body []byte) []byte {
	if to == provider.Chat && bodyHas(body, `"reasoning"`) && geminiCompat(p.VendorHost(), topGet(body, "model").String()) {
		return withoutTopMember(body, "reasoning")
	}
	return body
}

// A relay may mask the parameters path in a Google schema error.
var maskedSchemaWords = lazyre.New(`(?i)function_declarations\[\d+\]\.(\*\*\*)+\.properties\[`)

func schemaShapeRefused(body []byte) bool {
	return shapeWords.Match(body) || maskedSchemaWords.Match(body)
}

// These messages are examined only inside an upstream error object's message.
var relayPolicyCode = lazyre.New(`(?i)\(code:\s*([a-z][a-z0-9_]*)\s*\)`)

const highRiskRefusalZH = "该分组已拦截高风险请求，请调整输入后重试"

func relayPolicyReason(msg string) (string, bool) {
	if strings.HasPrefix(strings.TrimSpace(msg), highRiskRefusalZH) {
		return "high risk", true
	}
	if m := relayPolicyCode.FindStringSubmatch(msg); m != nil {
		reason, ok := filterReasons[strings.ToLower(m[1])]
		return reason, ok
	}
	return "", false
}

// Some relays name an unsupported optional field before the refusal words.
var chineseRefusedOptionalFieldAfter = lazyre.New("(?:请求)?(?:字段|参数|属性)\\s*['\"\\x60「“]?([a-z_]+)['\"\\x60」”]?\\s*(?:(?:不被|不受)[^，。；;,\\n]{0,20}?(?:支持|允许|使用|识别|接受)|不支持|未支持|无法支持|无法使用)")

func relayOptionalFieldRefused(msg, field string) bool {
	for _, match := range chineseRefusedOptionalFieldAfter.FindAllStringSubmatch(msg, -1) {
		if match[1] == field {
			return true
		}
	}
	return false
}

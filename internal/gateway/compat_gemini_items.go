package gateway

import (
	"sort"
	"strings"

	"github.com/tidwall/gjson"
)

// collectGeminiBareArrays adds, for each array schema under root with no
// items and no prefixItems, where it opens: Google's Schema object
// requires items on an array (see geminiTypes). A tuple's prefixItems
// stands as it came, as an array with items keeps its own. A union node
// whose branches say array counts, once its type is in: modelsell takes
// the type for the node and wants items on it, though the array branch
// has its own.
func collectGeminiBareArrays(body []byte, node gjson.Result, bare *[]int) {
	switch {
	case node.IsArray():
		node.ForEach(func(_, v gjson.Result) bool {
			collectGeminiBareArrays(body, v, bare)
			return true
		})
	case node.IsObject():
		if node.Index > 0 && node.Index < len(body) && body[node.Index] == '{' && !node.Get("items").Exists() && !node.Get("prefixItems").Exists() {
			t := node.Get("type")
			// Typed array, a type list holding array (["array","null"]:
			// modelsell's MCP tools write param_types and headers so,
			// and Google's Schema object takes the list for a nullable
			// array but still requires items on it), or an untyped node
			// whose keywords say array (minItems and the like;
			// geminiTypes gives it "array" on the same walk, and
			// withGeminiItems re-walks the sent body). A type list with
			// no array goes as it came.
			if isArrayType(t) || (!t.Exists() && keywordType(node) == "array") {
				*bare = append(*bare, node.Index)
			}
		}
		node.ForEach(func(key, v gjson.Result) bool {
			switch key.String() {
			case "properties", "$defs", "definitions", "dependentSchemas", "patternProperties":
				v.ForEach(func(_, sub gjson.Result) bool {
					collectGeminiBareArrays(body, sub, bare)
					return true
				})
			case "items", "additionalProperties", "contains", "propertyNames", "then", "else", "allOf", "anyOf", "oneOf", "prefixItems", "unevaluatedProperties", "unevaluatedItems", "contentSchema":
				collectGeminiBareArrays(body, v, bare)
			}
			return true
		})
	}
}

// isArrayType is whether schema type t says array: the string "array",
// or a type list holding "array" (["array"], ["array","null"], ...).
// A list with no array goes as it came.
func isArrayType(t gjson.Result) bool {
	if t.String() == "array" && t.Type == gjson.String {
		return true
	}
	if t.IsArray() {
		for _, e := range t.Array() {
			if e.String() == "array" && e.Type == gjson.String {
				return true
			}
		}
	}
	return false
}

// withGeminiItems is body with "items":{} written after the opening brace
// of each array schema under its tools that has no items and no
// prefixItems (collectGeminiBareArrays). It runs on the body with its
// types in, so a node the type inserts made an array is filled like one
// the client typed; a body with no bare array goes byte for byte as it
// came.
func withGeminiItems(body []byte) []byte {
	tools := topGet(body, "tools")
	if !tools.IsArray() || tools.Index <= 0 {
		return body
	}
	var opens []int
	tools.ForEach(func(_, tool gjson.Result) bool {
		for _, at := range []string{"function.parameters", "parameters", "input_schema"} {
			if root := tool.Get(at); root.IsObject() {
				collectGeminiBareArrays(body, root, &opens)
			}
		}
		return true
	})
	if len(opens) == 0 {
		return body
	}
	sort.Ints(opens)
	var out strings.Builder
	out.Grow(len(body) + len(opens)*12)
	last := -1
	for _, at := range opens {
		if at == last {
			continue
		}
		out.Write(body[last+1 : at+1])
		out.WriteString(`"items":{},`)
		last = at
	}
	out.Write(body[last+1:])
	return []byte(out.String())
}

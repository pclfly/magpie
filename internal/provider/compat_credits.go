package provider

import (
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
)

// creditsLeft is a display that tells only what is left, as a plugin's
// "剩余 5000" does (Loomy's daily window, whose plugin sends the rest and
// its share, no total). The figure follows the word; a word naming tokens
// or requests is not credits, and a word naming a unit says which.
var creditsLeft = lazyre.New(`(?i)^\s*([$¥￥€])?\s*([\d.,]*\d(?:e[+-]?\d+)?)\s*([kmb]\b|万|亿)?\s*(.*?)\s*$`)

// leftWord is a display's word for "what is left", as plugins write it:
// a figure after it counts as credits unless a word after the figure names
// something else (tokens, requests)
var leftWords = []string{"剩余", "剩餘", "残り", "left", "remaining"}

// leftCredits reads a display that tells only what is left ("剩余 5000"):
// the figure, and the unit its sign or a word in it names ("" for none).
// A word naming anything else (tokens, requests) is not credits.
func leftCredits(d string) (float64, string, bool) {
	if i := strings.Index(d, "·"); i >= 0 {
		d = d[:i]
	}
	d = strings.TrimSpace(d)
	low := strings.ToLower(d)
	for _, word := range leftWords {
		if strings.HasPrefix(low, word) {
			d = strings.TrimSpace(d[len(word):])
			break
		}
	}
	m := creditsLeft.FindStringSubmatch(d)
	if m == nil {
		return 0, "", false
	}
	n, ok := creditsNumber(m[2], m[3])
	if !ok {
		return 0, "", false
	}
	unit := ""
	switch {
	case m[1] != "":
		unit = creditUnit(m[1])
	case m[4] != "" && creditUnit(m[4]) == "":
		unit = "-" // a word, and not credits: tokens, requests
	case m[4] != "":
		unit = creditUnit(m[4])
	}
	return n, unit, true
}

// displayOrLeftCredits reads a vendor count or reconstructs it from a
// remaining amount and a known used share. A fully spent share is ambiguous.
func displayOrLeftCredits(w QuotaWindow) (used, total float64, unit string, ok bool) {
	if used, total, unit, ok = displayCredits(w.Display); ok {
		return
	}
	left, unit, ok := leftCredits(w.Display)
	if !ok || unit == "-" || w.Used < 0 || w.Used >= 100 {
		return 0, 0, "", false
	}
	used = w.Used / 100 * (left / (1 - w.Used/100))
	if w.Used == 0 {
		used = 0
	}
	if unit == "" && strings.HasPrefix(strings.TrimSpace(w.Display), "剩余") {
		unit = "credits"
	}
	return used, left + used, unit, true
}

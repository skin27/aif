package orchestrator

import "unicode"

// MaxReasonRunes is the most characters a reason holds.
const MaxReasonRunes = 300

// OneLine makes a reason of any text: one line of printable characters, runs
// of white space as one space, at most MaxReasonRunes characters, ending in
// an ellipsis when it was cut. The text is data, often quoted from a runtime:
// it is shortened, never read.
func OneLine(text string) string {
	out := make([]rune, 0, 64)
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			space = len(out) > 0
			continue
		}
		if space {
			out = append(out, ' ')
			space = false
		}
		out = append(out, r)
		if len(out) > MaxReasonRunes {
			out = out[:MaxReasonRunes]
			out[MaxReasonRunes-1] = '…'
			break
		}
	}
	return string(out)
}

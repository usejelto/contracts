package wirecheck

import (
	"strings"
)

// C17 debug lines use "jelto: "; payloads use "jelto: POST " plus the exact body.
// Wire string escaping keeps each body on one line. Skip unrelated application logs.

const (
	linePrefix = "jelto: "
	postPrefix = "jelto: POST "
)

// Kind classifies one captured log line.
type Kind uint8

const (
	// KindOther is a line the SDK did not write.
	KindOther Kind = iota
	// KindPost is a request body, to be validated.
	KindPost
	// KindClientLoss is a value rejected before sending, invisible to server counters.
	KindClientLoss
	// KindServerRejection echoes a rejection already counted by the server (wire §6).
	KindServerRejection
	// KindBatchDropped identifies a whole-batch 400/402. Envelope failures may occur
	// before product resolution and therefore have no attributable server counter.
	KindBatchDropped
	// KindFlushGaveUp is data lost at process exit (the flush is best effort).
	KindFlushGaveUp
	// KindOperational is a retry, a kill switch, a backoff note. Not a loss.
	KindOperational
)

// lossRule matches one family of client-side loss messages.
type lossRule struct {
	match  string // a prefix of the message, or a substring when `contains`
	source string // which SDK writes it
	lost   string // what did not reach the server
	// contains makes `match` a substring test instead of a prefix test, for the
	// messages whose distinguishing text is not at the front.
	contains bool
}

const (
	lostEvent      = "the whole event"
	lostEverything = "EVERYTHING -- the SDK is inactive and sends nothing"
)

// The loss vocabulary of the Swift, Electron, Tauri and .NET SDKs; the first
// matching rule wins. Some losses carry no "drop" prefix, and an inactive SDK
// suppresses all traffic. The last rule makes any other "drop" line a loss, so
// a message this table does not know yet fails the check instead of passing it.
var lossRules = []lossRule{
	{match: "drop init", source: "Swift, Electron, Tauri", lost: lostEverything},
	{match: "drop event", source: "every SDK", lost: lostEvent},
	{match: "drop onboarding", source: "every SDK", lost: lostEvent},
	{match: "drop props: ", source: ".NET", lost: lostEvent},
	{match: "drop app_updated: ", source: ".NET", lost: lostEvent},
	{match: "drop heartbeat: ", source: ".NET", lost: lostEvent},
	{match: "drop install property", source: "every SDK", lost: "one install property; the heartbeat is still sent without it"},
	{match: "drop install_origin: ", source: "Electron, Tauri", lost: "`install_origin` passed as an install property"},
	{match: "drop setprops: ", source: "every SDK", lost: "the whole setProps call"},
	{match: "drop app slug", source: "Swift, Electron, Tauri", lost: "the `a` field; `app` falls back to `os`"},
	{match: "client version ", source: "Swift, Electron", lost: "the `v` field; the Ops card cannot name the release"},
	{match: "`os` is macos|windows|linux", source: "Swift, Electron", lost: lostEverything, contains: true},
	{match: "`arch` is arm64|x64|x86", source: "Swift, Electron", lost: lostEverything, contains: true},
	{match: "unsupported desktop platform", source: ".NET", lost: lostEverything},
	{match: "the client is inactive", source: "Swift", lost: lostEverything, contains: true},
	{match: "SDK inactive", source: "Electron, .NET", lost: lostEverything, contains: true},
	{match: "SDK is inactive", source: "Electron", lost: lostEverything, contains: true},
	{match: "drop ", source: "unknown; add a rule for it", lost: "a value the SDK refused"},
}

// Line is one classified line of a capture.
type Line struct {
	Number  int
	Kind    Kind
	Message string // the line with "jelto: " stripped; for KindPost, the body
	Lost    string // KindClientLoss only: what did not reach the server
	Source  string // KindClientLoss only: the SDK call site
}

// Classify decides what one raw capture line is. `number` is 1-indexed and is
// carried through so a report can point at the capture.
func Classify(number int, raw string) Line {
	line := Line{Number: number, Kind: KindOther}
	if !strings.HasPrefix(raw, linePrefix) {
		return line
	}
	if strings.HasPrefix(raw, postPrefix) {
		line.Kind = KindPost
		line.Message = raw[len(postPrefix):]
		return line
	}
	message := raw[len(linePrefix):]
	line.Message = message

	for _, rule := range lossRules {
		hit := strings.HasPrefix(message, rule.match)
		if rule.contains {
			hit = strings.Contains(message, rule.match)
		}
		if !hit {
			continue
		}
		// `client version ` also prefixes no other message, but assert the tail
		// so a future non-loss line starting the same way is not miscounted.
		if rule.match == "client version " && !strings.Contains(message, "is omitted") {
			continue
		}
		line.Kind = KindClientLoss
		line.Lost = rule.lost
		line.Source = rule.source
		return line
	}

	switch {
	case strings.HasPrefix(message, "event ") && strings.Contains(message, " rejected: "):
		line.Kind = KindServerRejection
	case strings.HasPrefix(message, "batch dropped: "):
		line.Kind = KindBatchDropped
	case strings.HasPrefix(message, "termination flush gave up"):
		line.Kind = KindFlushGaveUp
	default:
		line.Kind = KindOperational
	}
	return line
}

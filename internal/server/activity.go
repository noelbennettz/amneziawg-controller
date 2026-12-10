package server

import (
	"strings"

	"amneziawg-controller/internal/store"
)

// The activity list is the one place an ordinary operator reads the command
// queue, so it says what was asked rather than what was sent: "Stop hk-01 ·
// done" instead of "POST /api/servers/82e835/stop acked 200". The method and
// the path are still in the model, and the Advanced section is where somebody
// who wants them looks.
//
// The label a handler sets is the source: every action in this panel labels
// itself "<verb>-<object>", which is also the filename a download keeps. This
// table is that vocabulary spelled out, and a label that is not in it falls back
// to the request itself rather than to nothing.
var verbPhrases = []struct {
	prefix  string
	phrase  string
	article string
}{
	{"create-server-", "Create server", ""},
	{"import-server", "Import a server from a .conf", ""},
	{"add-client-", "Add client", ""},
	{"resettraffic-", "Reset the counter for", ""},
	{"allowedips-", "Change the allowed IPs of", ""},
	{"isettings-", "Change the I-settings of", ""},
	{"suspendtime-", "Change the expiry of", ""},
	{"delete-", "Delete", ""},
	{"suspend-", "Suspend", ""},
	{"activate-", "Activate", ""},
	{"update-", "Change", ""},
	{"start-", "Start", ""},
	{"stop-", "Stop", ""},
}

// sentenceOf turns one command into the line an operator reads.
func sentenceOf(cmd store.Command) string {
	label := cmd.Label
	if strings.HasPrefix(label, "view:") {
		return "Read " + readSentence(label)
	}
	for _, verb := range verbPhrases {
		if !strings.HasPrefix(label, verb.prefix) {
			continue
		}
		object := strings.TrimPrefix(label, verb.prefix)
		if object == "" {
			return verb.phrase
		}
		return verb.phrase + " " + object
	}
	return cmd.Method + " " + cmd.Path
}

// readSentence names a read from its label, "view:server-info:s9".
func readSentence(label string) string {
	name := strings.TrimPrefix(label, "view:")
	if i := strings.IndexByte(name, ':'); i >= 0 {
		name = name[:i]
	}
	if view, ok := readViewByName(name); ok {
		return strings.ToLower(view.Label[:1]) + view.Label[1:]
	}
	return "from the box"
}

// stateWord is the state a person reads, not the state the queue stores.
func stateWord(state string) string {
	switch state {
	case store.StatePending:
		return "queued"
	case store.StateOffered:
		return "sent"
	case store.StateAcked:
		return "done"
	case store.StateFailed:
		return "failed"
	case store.StateExpired:
		return "expired"
	}
	return state
}

// activityViews is the command history without the reads. A read is an answer
// with a card of its own; listing eighteen of them as "activity" buries the two
// things an operator actually did.
func (s *Server) activityViews(rowID string) []commandView {
	all := s.commandViews(rowID)
	out := make([]commandView, 0, len(all))
	for _, cmd := range all {
		if strings.HasPrefix(cmd.Label, "view:") {
			continue
		}
		out = append(out, cmd)
	}
	return out
}

// wrapOne is wrap for a single read, which is how a client's three answers are
// made.
func (c cardCtx) wrapOne(read readResult) readCard {
	read.Tone = readTone(read)
	return readCard{readResult: read, RowID: c.RowID, CSRF: c.CSRF, Back: c.Back}
}

// readTone is the badge tone of a read: a fresh answer takes the colour of its
// outcome, and a read still in flight the colour of its state.
func readTone(read readResult) string {
	switch {
	case read.Fresh && read.Error != "":
		return "bad"
	case read.Fresh:
		return "ok"
	default:
		return toneOf(read.State)
	}
}

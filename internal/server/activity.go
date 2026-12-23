package server

import (
	"sort"
	"strings"

	"amneziawg-controller/internal/store"
)

// The activity list is the one place an ordinary operator reads the command
// queue, so it says what was asked rather than what was sent: "Stop hk-01 ·
// done" instead of "POST /api/servers/82e835/stop acked 200". The method and
// the path are still in the model, and the Activity page is where somebody who
// wants them looks.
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
	{"delete-", "Delete", ""},
	{"suspend-", "Suspend", ""},
	{"activate-", "Activate", ""},
	{"update-", "Change", ""},
	{"start-", "Start", ""},
	{"stop-", "Stop", ""},
}

// sentenceOf turns one command into the line an operator reads. The verbs are
// dictionary keys, so the same command reads as a sentence in each language -
// with the object's own name left alone, because a box's name is not a key.
func sentenceOf(cmd store.Command, t func(string) string) string {
	label := cmd.Label
	if strings.HasPrefix(label, "view:") {
		return t("Read") + " " + readSentence(label, t)
	}
	for _, verb := range verbPhrases {
		if !strings.HasPrefix(label, verb.prefix) {
			continue
		}
		object := strings.TrimPrefix(label, verb.prefix)
		if object == "" {
			return t(verb.phrase)
		}
		return t(verb.phrase) + " " + object
	}
	return cmd.Method + " " + cmd.Path
}

// readSentence names a read from its label, "view:server-info:s9". The label is
// the dictionary's own key, so it is translated where it is shown.
func readSentence(label string, t func(string) string) string {
	name := strings.TrimPrefix(label, "view:")
	if i := strings.IndexByte(name, ':'); i >= 0 {
		name = name[:i]
	}
	if view, ok := readViewByName(name); ok {
		return t(view.Label)
	}
	return t("from the box")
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
func (s *Server) activityViews(rowID, lang string) []commandView {
	commands := s.store.Commands(rowID)
	out := make([]commandView, 0, len(commands))
	for _, cmd := range commands {
		if strings.HasPrefix(cmd.Label, "view:") {
			continue
		}
		out = append(out, s.commandViewOf(cmd, lang))
	}
	return out
}

// wrapOne is wrap for a single read, which is how a client's three answers are
// made.
func (c cardCtx) wrapOne(read readResult) readCard {
	read.Tone = readTone(read)
	return readCard{readResult: read, RowID: c.RowID, CSRF: c.CSRF, Back: c.Back, Fetch: true}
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

// workWindow is how long a settled command stays in the status strip at the
// top of an installation or server page. Long enough to see the answer after
// the redirect; the Activity page keeps the full trail.
const workWindow = 15 * 60

// recentWork is the small status strip an operator sees right after pressing a
// form button: newest non-read commands that are still in flight, or that
// settled recently. Pending work stays until it settles even past the window.
func (s *Server) recentWork(rowID, lang, sid string, now float64) []commandView {
	commands := s.store.Commands(rowID)
	recent := make([]store.Command, 0, 4)
	for _, cmd := range commands {
		if strings.HasPrefix(cmd.Label, "view:") {
			continue
		}
		if sid != "" && !pathUnderServer(cmd.Path, sid) {
			continue
		}
		pending := cmd.State == store.StatePending || cmd.State == store.StateOffered
		if !pending && now-cmd.CreatedAt > workWindow {
			continue
		}
		recent = append(recent, cmd)
	}
	if len(recent) == 0 {
		return nil
	}
	sort.SliceStable(recent, func(i, j int) bool {
		if recent[i].CreatedAt != recent[j].CreatedAt {
			return recent[i].CreatedAt > recent[j].CreatedAt
		}
		return recent[i].ID > recent[j].ID
	})
	if len(recent) > 4 {
		recent = recent[:4]
	}
	out := make([]commandView, 0, len(recent))
	for _, cmd := range recent {
		out = append(out, s.commandViewOf(cmd, lang))
	}
	return out
}

// pathUnderServer reports whether an API path belongs to one server and its
// clients, not to another server whose id merely starts with the same text.
func pathUnderServer(path, sid string) bool {
	prefix := "/api/servers/" + sid
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := path[len(prefix):]
	return rest == "" || strings.HasPrefix(rest, "/")
}

// workTone picks the callout tone for a command's state word.
func workTone(cv commandView) string {
	switch cv.State {
	case store.StateFailed:
		return "error"
	case store.StateAcked:
		return ""
	default:
		return "warn"
	}
}

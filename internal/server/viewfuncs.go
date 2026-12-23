package server

import (
	"fmt"
	"html/template"
	"time"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// templateFuncs are the few helpers the templates use. Times are epoch seconds
// everywhere else in this service; a human sees them only here.
func templateFuncs() template.FuncMap {
	return template.FuncMap{
		"when": func(epoch float64) string {
			if epoch == 0 {
				return "-"
			}
			return time.Unix(int64(epoch), 0).UTC().Format("2006-01-02 15:04 UTC")
		},
		"ago":  since,
		"span": since, // formats a duration that is already in seconds
		"since": func(epoch float64) string {
			if epoch == 0 {
				return "never"
			}
			return since(float64(time.Now().Unix()) - epoch)
		},
		"bytes":    humanBytes,
		"workTone": workTone,
		"join":     joinStrings,
		"pct": func(used, limit uint64) string {
			if limit == 0 {
				return ""
			}
			return fmt.Sprintf("%d%%", used*100/limit)
		},
	}
}

// since renders an age the way an operator reads it.
func since(seconds float64) string {
	switch {
	case seconds < 0:
		return "just now"
	case seconds < 90:
		return fmt.Sprintf("%.0fs", seconds)
	case seconds < 5400:
		return fmt.Sprintf("%.0fm", seconds/60)
	case seconds < 172800:
		return fmt.Sprintf("%.1fh", seconds/3600)
	default:
		return fmt.Sprintf("%.0fd", seconds/86400)
	}
}

func humanBytes(v uint64) string {
	const unit = 1024
	if v < unit {
		return fmt.Sprintf("%d B", v)
	}
	value := float64(v)
	for _, name := range []string{"KiB", "MiB", "GiB", "TiB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, name)
		}
	}
	return fmt.Sprintf("%.0f PiB", value/unit)
}

func joinStrings(items []string) string {
	out := ""
	for i, item := range items {
		if i > 0 {
			out += ", "
		}
		out += item
	}
	return out
}

func shortCommit(commit string) string {
	if len(commit) > 8 {
		return commit[:8]
	}
	return commit
}

// hasScope reports whether the installation's credential reaches an area.
func hasScope(scopes []string, want string) bool {
	for _, scope := range scopes {
		if scope == want {
			return true
		}
	}
	return false
}

// toneOf maps a state word onto one of the badge tones the stylesheet has. It
// exists because a template must not put a data value into a class name: a class
// is global, an event kind is a word like "login", and a collision between the
// two is silent in the browser and absurd on the page (AGENTS.md records the one
// that cost a session).
//
// The vocabulary is the wire's, so a state this table does not know is drawn
// neutral rather than guessed at.
func toneOf(state string) string {
	switch state {
	case "live", "active", "running", "acked", "enrolled", "ok", "command-acked":
		return "ok"
	case "stale", "offered", "pending", "queued", "suspended", "expired",
		"contract-too-new", "login-failed", "command-expired", "join-key-revoked":
		return "warn"
	case "silent", "failed", "stopped", "conflict", "beat-refused", "revoked",
		"store-error", "command-failed":
		return "bad"
	case "command-queued", "join-key-issued", "renamed", "rotated", "setup", "account-created", "account-updated":
		return "accent"
	case "account-deleted":
		return "warn"
	}
	return "neutral"
}

// rowOf projects a row for the templates.
func (s *Server) rowOf(row store.Installation) rowView {
	now := float64(time.Now().Unix())
	status, age := store.Staleness(row, now)
	return rowView{
		ID:         row.ID,
		Name:       row.Name,
		Status:     status,
		Tone:       toneOf(status),
		Since:      since(age),
		Version:    row.Version,
		Commit:     shortCommit(row.Commit),
		APIVersion: row.APIVersion,
		Mode:       row.Mode,
		Servers:    row.TotalServers,
		Clients:    row.TotalClients,
		Active:     row.ActiveServers,
		LastSeen:   row.LastSeen,
		LastIP:     row.LastIP,
		Conflict:   row.Conflict,
		// Scopes and Interval are the summary page's, and it fills them where it
		// draws them: the fleet table would pay for both on every row.
	}
}

// serverViews projects the installation page's server cards: what the last beat
// said, and nothing that would need asking.
func (s *Server) serverViews(row store.Installation, ctx cardCtx) []serverView {
	if row.Inventory == nil {
		return nil
	}
	out := make([]serverView, 0, len(row.Inventory.Servers))
	for _, server := range row.Inventory.Servers {
		sv := serverView{
			ID:       server.ID,
			Name:     server.Name,
			Protocol: server.Protocol,
			Status:   server.Status,
			Tone:     toneOf(server.Status),
			Endpoint: server.Endpoint,
			Subnet:   server.Subnet,
			PublicIP: server.PublicIP,
			Port:     server.Port,
			Active:   server.Status == "running" || server.Status == "active",
		}
		for _, client := range server.Clients {
			// The installation page lists the client's identity and counters,
			// never its read cards, so it does not pay for command lookups.
			sv.Clients = append(sv.Clients, s.clientViewOf(row, server.ID, client, ctx, nil, false))
		}
		out = append(out, sv)
	}
	return out
}

// clientViewOf is one client row. When withReads is true its three reads are
// looked up in the page's one label map, not queued: a row shows an answer that
// exists, and offers the button that asks otherwise.
func (s *Server) clientViewOf(row store.Installation, sid string, client contract.InventoryClient, ctx cardCtx, latest map[string]store.Command, withReads bool) clientView {
	now := float64(time.Now().Unix())
	cv := clientView{
		ID:           client.ID,
		Name:         client.Name,
		Status:       client.Status,
		Tone:         toneOf(client.Status),
		ClientIP:     client.ClientIP,
		AllowedIPs:   client.AllowedIPs,
		TrafficUsed:  client.TrafficUsed,
		TrafficLimit: client.TrafficLimit,
		Suspended:    client.SuspendAt != nil,
	}
	if client.SuspendAt != nil {
		cv.SuspendAt = *client.SuspendAt
		// A suspended client is not "active" whatever the box last called it.
		cv.Tone = "warn"
	}
	if withReads {
		back := serverPagePath(row.ID, sid, "clients") + "?open=" + client.ID
		read := func(name string) readCard {
			view, ok := readViewByName(name)
			if !ok {
				return readCard{}
			}
			card := ctx.wrapOne(s.readResultOf(row, view, sid, client.ID, now, latest))
			card.Back = back
			return card
		}
		cv.Config = read("client-config")
		cv.Config.Fetch = false
		cv.Both = read("client-config-both")
		cv.Link = read("client-link")
	}
	return cv
}

// instanceOf projects the facts the summary page shows from the document.
func (s *Server) instanceOf(row store.Installation) instanceView {
	return instanceView{
		InstanceID: row.InstanceID,
		APIVersion: row.APIVersion,
		Version:    row.Version,
		Commit:     shortCommit(row.Commit),
		Mode:       row.Mode,
		Scopes:     joinStrings(row.Scopes),
		UptimeAge:  uptimeAge(row.Uptime, float64(time.Now().Unix())),
	}
}

// installationReads is the cards on the installation page.
func (s *Server) installationReads(row store.Installation) []readResult {
	now := float64(time.Now().Unix())
	latest := s.store.LatestCommandsByLabel(row.ID)
	out := make([]readResult, 0, len(readViews))
	for _, name := range installationReadsUsed {
		if view, ok := readViewByName(name); ok {
			out = append(out, s.readResultOf(row, view, "", "", now, latest))
		}
	}
	return out
}

// serverDetail is the page of one server: its inventory entry, its clients with
// their answers on the clients page, and the three reads on the diagnostics
// page. Other sections do not pay for either lookup.
func (s *Server) serverDetail(row store.Installation, sid, section string, ctx cardCtx) (*serverDetailView, []readResult) {
	now := float64(time.Now().Unix())
	detail := &serverDetailView{ID: sid, Name: sid}
	withClients := section == "clients"
	withReads := section == "diagnostics"
	var latest map[string]store.Command
	if withClients || withReads {
		latest = s.store.LatestCommandsByLabel(row.ID)
	}
	if row.Inventory != nil {
		for _, server := range row.Inventory.Servers {
			if server.ID != sid {
				continue
			}
			detail = &serverDetailView{
				ID:           server.ID,
				Name:         server.Name,
				Protocol:     server.Protocol,
				Status:       server.Status,
				Tone:         toneOf(server.Status),
				Endpoint:     server.Endpoint,
				Subnet:       server.Subnet,
				PublicIP:     server.PublicIP,
				Port:         server.Port,
				ClientsCount: server.ClientsCount,
				Known:        true,
				Active:       server.Status == "running" || server.Status == "active",
			}
			if withClients {
				for _, client := range server.Clients {
					detail.Clients = append(detail.Clients, s.clientViewOf(row, sid, client, ctx, latest, true))
				}
			}
			break
		}
	}
	reads := make([]readResult, 0, 3)
	if withReads {
		for _, name := range serverReadsUsed {
			if view, ok := readViewByName(name); ok {
				reads = append(reads, s.readResultOf(row, view, sid, "", now, latest))
			}
		}
	}
	return detail, reads
}

// commandViewOf turns one stored command into the words a page shows.
func (s *Server) commandViewOf(cmd store.Command, lang string) commandView {
	cv := commandView{
		ID:        cmd.ID,
		Label:     cmd.Label,
		Method:    cmd.Method,
		Path:      cmd.Path,
		State:     cmd.State,
		StateWord: stateWord(cmd.State),
		Tone:      toneOf(cmd.State),
		Sentence:  sentenceOf(cmd, func(key string) string { return s.text(lang, key) }),
		When:      cmd.CreatedAt,
		Attempts:  cmd.Attempts,
	}
	if cmd.Result != nil {
		cv.Status = cmd.Result.Status
		cv.Error = cmd.Result.Error
	}
	return cv
}

// uptimeAge reads the installation's uptime field as an age. A box reports
// seconds since it started; a build that reports the epoch in the same field is
// not worth a support ticket, so both forms land as "how long ago".
func uptimeAge(value, now float64) float64 {
	if value <= 0 {
		return 0
	}
	if value > 1e9 { // an epoch timestamp rather than a duration
		return now - value
	}
	return value
}

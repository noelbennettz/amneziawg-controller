package server

import (
	"fmt"
	"html/template"
	"time"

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
		"ago": since,
		"since": func(epoch float64) string {
			if epoch == 0 {
				return "never"
			}
			return since(float64(time.Now().Unix()) - epoch)
		},
		"bytes": humanBytes,
		"join":  joinStrings,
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

// rowOf projects a row for the templates.
func (s *Server) rowOf(row store.Installation) rowView {
	now := float64(time.Now().Unix())
	status, age := store.Staleness(row, now)
	return rowView{
		ID:         row.ID,
		Name:       row.Name,
		Status:     status,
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
		Scopes:     joinStrings(row.Scopes),
		Interval:   fmt.Sprintf("%.0fs", store.EffectiveInterval(row)),
	}
}

// serverViews and commandViews project the detail page's data.
func (s *Server) serverViews(row store.Installation) []serverView {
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
			Endpoint: server.Endpoint,
			Subnet:   server.Subnet,
		}
		for _, client := range server.Clients {
			sv.Clients = append(sv.Clients, clientView{
				ID:           client.ID,
				Name:         client.Name,
				Status:       client.Status,
				ClientIP:     client.ClientIP,
				AllowedIPs:   client.AllowedIPs,
				TrafficUsed:  client.TrafficUsed,
				TrafficLimit: client.TrafficLimit,
				Suspended:    client.SuspendAt != nil,
			})
		}
		out = append(out, sv)
	}
	return out
}

func (s *Server) commandViews(rowID string) []commandView {
	commands := s.store.Commands(rowID)
	out := make([]commandView, 0, len(commands))
	for _, cmd := range commands {
		cv := commandView{
			ID:       cmd.ID,
			Label:    cmd.Label,
			Method:   cmd.Method,
			Path:     cmd.Path,
			State:    cmd.State,
			When:     cmd.CreatedAt,
			Attempts: cmd.Attempts,
		}
		if cmd.Result != nil {
			cv.Status = cmd.Result.Status
			cv.Error = cmd.Result.Error
			cv.Truncated = cmd.Result.Truncated
			cv.HasBody = cmd.Result.Body != ""
		}
		out = append(out, cv)
	}
	return out
}

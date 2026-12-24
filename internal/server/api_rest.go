package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// decodeAPIJSON decodes one JSON body with UseNumber so integers do not pass
// through float64 before a builder validates them.
func decodeAPIJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return fail(fiber.StatusBadRequest, "the body is not valid JSON")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fail(fiber.StatusBadRequest, "the body is not valid JSON")
	}
	return nil
}

// apiOperationRequest is the body of POST /api/operations/{name}.
type apiOperationRequest struct {
	InstallationID string         `json:"installation_id"`
	ServerID       string         `json:"server_id,omitempty"`
	ClientID       string         `json:"client_id,omitempty"`
	Params         map[string]any `json:"params,omitempty"`
	DryRun         bool           `json:"dry_run,omitempty"`
}

func decodeAPIOperationBody(c fiber.Ctx) (apiOperationRequest, error) {
	var req apiOperationRequest
	if len(bytes.TrimSpace(c.Body())) == 0 {
		return req, fail(fiber.StatusBadRequest, "a JSON body is required")
	}
	if err := decodeAPIJSON(c.Body(), &req); err != nil {
		return req, err
	}
	return req, nil
}

// apiOperation is POST /api/operations/{name}. It maps one typed operation to
// the same contract route and body builder the form uses, then queues a command
// (or returns a dry-run preview).
func (s *Server) apiOperation(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return fail(fiber.StatusUnauthorized, "authentication required")
	}
	req, err := decodeAPIOperationBody(c)
	if err != nil {
		return err
	}
	opName := strings.TrimPrefix(c.Path(), "/api/operations/")
	payload, status, err := s.invokeAPIOperation(c, principal, opName, req.InstallationID, req.ServerID, req.ClientID, req.Params, req.DryRun)
	if err != nil {
		return err
	}
	return c.Status(status).JSON(payload)
}

// invokeAPIOperation validates one operation, builds its request with the
// shared builder, and either previews (dry_run) or queues it. It returns the
// response status too: 202 when queued, 200 on a dry run.
func (s *Server) invokeAPIOperation(c fiber.Ctx, principal accounts.Principal, opName, instID, sid, cid string, rawParams map[string]any, dryRun bool) (fiber.Map, int, error) {
	op, ok := contract.OpByName(opName)
	spec, known := operationSpecOf(opName)
	if !ok || !known || spec.Permission == "" {
		return nil, 0, fail(fiber.StatusNotFound, "operation %q is not available", opName)
	}
	if !principal.Has(spec.Permission) {
		return nil, 0, fail(fiber.StatusForbidden, "this account may not run %s", op.Label)
	}
	if instID == "" {
		return nil, 0, fail(fiber.StatusBadRequest, "installation_id is required")
	}
	row, ok := s.store.Installation(instID)
	if !ok {
		return nil, 0, fail(fiber.StatusNotFound, "no such installation")
	}
	if !principal.CanAccessInstallation(row.ID) {
		return nil, 0, fail(fiber.StatusForbidden, "this account may not access installation %s", row.ID)
	}
	if !canCommand(row) {
		return nil, 0, fail(fiber.StatusConflict, "%s takes no work: its replies are not executed, or it speaks an older revision", row.Name)
	}
	if op.HasServer() && sid == "" {
		return nil, 0, fail(fiber.StatusBadRequest, "%s needs a server_id", op.Label)
	}
	if op.HasClient() && cid == "" {
		return nil, 0, fail(fiber.StatusBadRequest, "%s needs a client_id", op.Label)
	}
	if op.HasServer() && !validPathID(sid) {
		return nil, 0, fail(fiber.StatusBadRequest, "%q is not a valid server_id", sid)
	}
	if op.HasClient() && !validPathID(cid) {
		return nil, 0, fail(fiber.StatusBadRequest, "%q is not a valid client_id", cid)
	}
	for _, param := range spec.Params {
		if !param.Required {
			continue
		}
		if value, exists := rawParams[param.Name]; !exists || value == nil {
			return nil, 0, fail(fiber.StatusBadRequest, "missing required parameter %q", param.Name)
		}
	}

	fields, err := normalizeAPIParams(rawParams, spec.Params)
	if err != nil {
		return nil, 0, err
	}
	raw := ""
	switch opName {
	case "server.create":
		raw, err = buildCreateServer(fields)
	case "server.import":
		raw, err = buildImportServer(fields)
	case "server.update":
		raw, err = buildServerUpdate(fields)
	case "server.delete":
		if fieldString(fields, "confirm") != s.serverName(row, sid) {
			err = fail(fiber.StatusBadRequest, "type the server's name to confirm the deletion")
		}
	case "client.add":
		raw, err = buildAddClient(fields)
	case "client.update":
		raw, err = buildClientUpdate(fields)
	case "client.allowedips":
		b := body{}
		b.set("allowed_ips", fieldString(fields, "allowed_ips"))
		raw, err = b.json()
	case "client.isettings":
		apply := true
		if value, e := fieldBool(fields, "apply_i_settings"); e != nil {
			err = e
		} else if value != nil {
			apply = *value
		}
		if err == nil {
			settings, _ := fieldISettings(fields)
			if settings == nil {
				settings = map[string]string{}
			}
			b := body{}
			b.set("apply_i_settings", apply)
			b.set("i_settings", settings)
			raw, err = b.json()
		}
	case "client.suspendtime":
		rawAt := fieldString(fields, "suspend_at")
		if rawAt == "" {
			b := body{}
			b.set("suspend_at", "")
			raw, err = b.json()
		} else if at, _, e := fieldTime(fields, "suspend_at"); e != nil {
			err = e
		} else {
			b := body{}
			b.set("suspend_at", at)
			raw, err = b.json()
		}
	default:
		if len(fields) > 0 {
			err = fail(fiber.StatusBadRequest, "unknown parameter for %s", opName)
		}
	}
	if err != nil {
		return nil, 0, err
	}
	path := op.Path(sid, cid)
	if !hasScope(row.Scopes, op.Scope) {
		return nil, 0, fail(fiber.StatusForbidden,
			"%s's credential does not reach %q (it has %s)", row.Name, op.Scope, joinStrings(row.Scopes))
	}

	label := s.apiCommandLabel(row, op, sid, cid, fields)
	if dryRun {
		preview := fiber.Map{
			"dry_run":         true,
			"valid":           true,
			"operation":       op.Name,
			"installation_id": row.ID,
			"method":          op.Method,
			"path":            path,
			"label":           label,
		}
		if raw != "" {
			var bodyValue any
			if json.Unmarshal([]byte(raw), &bodyValue) == nil {
				preview["body"] = bodyValue
			} else {
				preview["body"] = raw
			}
		}
		return preview, fiber.StatusOK, nil
	}
	cmd, err := s.queueOp(c, row, opName, sid, cid, raw, label)
	if err != nil {
		return nil, 0, err
	}
	return fiber.Map{
		"command_id":      cmd.ID,
		"state":           cmd.State,
		"operation":       op.Name,
		"installation_id": row.ID,
		"method":          cmd.Method,
		"path":            cmd.Path,
		"expires_at":      cmd.ExpiresAt,
		"status_url":      "/api/commands/" + cmd.ID,
	}, fiber.StatusAccepted, nil
}

func (s *Server) apiCommandLabel(row store.Installation, op contract.Op, sid, cid string, fields mapFields) string {
	if op.Method == fiber.MethodGet {
		for _, view := range readViews {
			if view.Op == op.Name {
				return readKey(view.Name, sid, cid)
			}
		}
		return "view:" + op.Name
	}
	switch op.Name {
	case "server.create":
		return "create-server-" + fieldString(fields, "name")
	case "server.import":
		return "import-server"
	case "server.update":
		return "update-" + s.serverName(row, sid)
	case "server.delete":
		return "delete-" + s.serverName(row, sid)
	case "server.start", "server.stop":
		return strings.TrimPrefix(op.Name, "server.") + "-" + s.serverName(row, sid)
	case "client.add":
		return "add-client-" + fieldString(fields, "name")
	case "client.update":
		return "update-" + s.clientName(row, sid, cid)
	case "client.allowedips":
		return "allowedips-" + s.clientName(row, sid, cid)
	case "client.isettings":
		return "isettings-" + s.clientName(row, sid, cid)
	case "client.resettraffic":
		return "resettraffic-" + s.clientName(row, sid, cid)
	case "client.suspendtime":
		return "suspendtime-" + s.clientName(row, sid, cid)
	case "client.suspend":
		return "suspend-" + s.clientName(row, sid, cid)
	case "client.activate":
		return "activate-" + s.clientName(row, sid, cid)
	case "client.delete":
		return "delete-" + s.clientName(row, sid, cid)
	}
	return "api-" + op.Name
}

func (s *Server) apiMe(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	return c.JSON(principalAPIView(principal))
}

func (s *Server) apiVersion(c fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"version":    s.cfg.Version,
		"commit":     s.cfg.Commit,
		"build_time": s.cfg.BuildTime,
		"go_version": runtime.Version(),
	})
}

func (s *Server) apiInstallationPayload(row store.Installation, now float64) fiber.Map {
	status, age := store.Staleness(row, now)
	scopes := row.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return fiber.Map{
		"id":                row.ID,
		"name":              row.Name,
		"instance_id":       row.InstanceID,
		"status":            status,
		"age_seconds":       age,
		"last_seen":         row.LastSeen,
		"last_ip":           row.LastIP,
		"observed_interval": row.ObservedInterval,
		"api_version":       row.APIVersion,
		"version":           row.Version,
		"commit":            row.Commit,
		"mode":              row.Mode,
		"rpc":               row.RPC,
		"scopes":            scopes,
		"total_servers":     row.TotalServers,
		"total_clients":     row.TotalClients,
		"active_servers":    row.ActiveServers,
		"inventory":         row.Inventory,
	}
}

func (s *Server) apiInstallations(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	rows := s.visibleInstallations(principal)
	now := float64(time.Now().Unix())
	out := make([]fiber.Map, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.apiInstallationPayload(row, now))
	}
	return c.JSON(fiber.Map{"installations": out, "server_time": now})
}

func (s *Server) apiInstallation(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	row, ok := s.store.Installation(strings.Clone(c.Params("id")))
	if !ok || !principal.CanAccessInstallation(row.ID) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.JSON(fiber.Map{"installation": s.apiInstallationPayload(row, float64(time.Now().Unix())), "server_time": time.Now().Unix()})
}

func (s *Server) apiEvents(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 5000 {
			return fail(fiber.StatusBadRequest, "limit must be an integer between 1 and 5000")
		}
		limit = value
	}
	events := s.store.Events(limit)
	if !principal.AllInstallations() {
		filtered := make([]store.Event, 0, len(events))
		for _, event := range events {
			if event.Installation != "" && principal.CanAccessInstallation(event.Installation) {
				filtered = append(filtered, event)
			}
		}
		events = filtered
	}
	return c.JSON(fiber.Map{"events": events})
}

// apiCommandPayload decodes a command's result body for an API caller without
// exposing any stored credential. The result body is the installation's own
// API answer, capped upstream.
func apiCommandPayload(cmd store.Command) fiber.Map {
	out := fiber.Map{
		"id":              cmd.ID,
		"installation_id": cmd.Installation,
		"label":           cmd.Label,
		"method":          cmd.Method,
		"path":            cmd.Path,
		"state":           cmd.State,
		"created_at":      cmd.CreatedAt,
		"expires_at":      cmd.ExpiresAt,
		"attempts":        cmd.Attempts,
		"settled":         cmd.State == store.StateAcked || cmd.State == store.StateFailed || cmd.State == store.StateExpired,
	}
	if cmd.Result == nil {
		out["result"] = nil
		return out
	}
	result := fiber.Map{
		"status":    cmd.Result.Status,
		"truncated": cmd.Result.Truncated,
		"at":        cmd.Result.At,
	}
	if cmd.Result.Error != "" {
		result["error"] = cmd.Result.Error
	}
	if cmd.Result.Body != "" {
		raw, err := base64.StdEncoding.DecodeString(cmd.Result.Body)
		if err != nil {
			result["body_error"] = "the stored body is not base64"
		} else {
			result["body"] = string(raw)
		}
	}
	out["result"] = result
	return out
}

// apiCommand is GET /api/commands/{id}. wait=N holds the request up to 25
// seconds for the next beat's result, so an agent can avoid busy polling.
func (s *Server) apiCommand(c fiber.Ctx) error {
	id := strings.Clone(c.Params("id"))
	wait := 0
	if raw := strings.TrimSpace(c.Query("wait")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			return fail(fiber.StatusBadRequest, "wait must be an integer between 0 and 25")
		}
		wait = value
		if wait < 0 {
			wait = 0
		}
		if wait > 25 {
			wait = 25
		}
	}
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	var cmd store.Command
	var ok bool
	for {
		cmd, ok = s.store.Command(id)
		if !ok {
			return fail(fiber.StatusNotFound, "no such command")
		}
		if wait == 0 || cmd.State == store.StateAcked || cmd.State == store.StateFailed || cmd.State == store.StateExpired || !time.Now().Before(deadline) {
			break
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-c.Context().Done():
			return c.JSON(apiCommandPayload(cmd))
		}
	}
	return c.JSON(apiCommandPayload(cmd))
}

package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// queueOp is the one place a command is built for a page's button: it looks the
// route up in the installation's allow list, checks the scope the installation
// reported, and queues it. Every action in the panel goes through here, so a new
// page cannot forget the gate.
func (s *Server) queueOp(c fiber.Ctx, row store.Installation, opName, sid, cid, rawBody, label string) (store.Command, error) {
	op, ok := contract.OpByName(opName)
	if !ok {
		return store.Command{}, fail(fiber.StatusBadRequest, "%q is not an operation this panel knows", opName)
	}
	if spec, known := operationSpecs[opName]; !known || spec.Permission == "" {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s is not offered by this panel", op.Label)
	}
	if !op.HasBody() {
		rawBody = ""
	}
	if op.HasServer() && sid == "" {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s needs a server", op.Label)
	}
	if op.HasClient() && cid == "" {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s needs a client", op.Label)
	}
	if op.HasServer() && !validPathID(sid) {
		return store.Command{}, fail(fiber.StatusBadRequest, "%q is not a valid server id", sid)
	}
	if op.HasClient() && !validPathID(cid) {
		return store.Command{}, fail(fiber.StatusBadRequest, "%q is not a valid client id", cid)
	}
	if !hasScope(row.Scopes, op.Scope) {
		return store.Command{}, fail(fiber.StatusForbidden,
			"%s's credential does not reach %q (it has %s)", row.Name, op.Scope, joinStrings(row.Scopes))
	}
	path := op.Path(sid, cid)
	if rawBody != "" {
		rawBody = base64Encode(rawBody)
	}
	cmd, err := s.store.QueueCommand(row.ID, op.Method, path, rawBody, label, s.actor(c))
	if err != nil {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	s.reg.Notify(row.ID)
	return cmd, nil
}

// validPathID keeps an id a single URL path segment. The path builder
// substitutes it unchanged into the installation's route, so a slash, query,
// fragment, percent escape or control character would let one operation reach
// another route.
func validPathID(id string) bool {
	if id == "" || id == "." || len(id) > 256 || strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == '~':
		default:
			return false
		}
	}
	return true
}

// guarded wraps the three checks every page action makes: a session, the CSRF
// token, and an installation that takes work at all.
func (s *Server) guarded(c fiber.Ctx) (store.Installation, error) {
	principal, ok := s.principal(c)
	if !ok {
		return store.Installation{}, fail(fiber.StatusUnauthorized, "sign in first")
	}
	if err := s.checkCSRF(c); err != nil {
		return store.Installation{}, err
	}
	row, ok := s.store.Installation(c.Params("id"))
	if !ok {
		return store.Installation{}, fail(fiber.StatusNotFound, "no such installation")
	}
	if !principal.CanAccessInstallation(row.ID) {
		return store.Installation{}, fail(fiber.StatusForbidden, "this account may not access installation %s", row.ID)
	}
	if !canCommand(row) {
		return store.Installation{}, fail(fiber.StatusConflict,
			"%s takes no work: its replies are not executed, or it speaks an older revision", row.Name)
	}
	return row, nil
}

// serverPagePath is one page of one server. The summary is the bare path, the
// rest carry their name.
func serverPagePath(rowID, sid, section string) string {
	path := "/installations/" + rowID + "/servers/" + sid
	if section == "" || section == "summary" {
		return path
	}
	return path + "/" + section
}

// serverBack is the path of a server, without a section.
func serverBack(rowID, sid string) string {
	return serverPagePath(rowID, sid, "summary")
}

// sidOf and cidOf read the two ids a route may carry. They are clones for the
// same reason every other string here is.
func sidOf(c fiber.Ctx) string { return strings.Clone(c.Params("sid")) }
func cidOf(c fiber.Ctx) string { return strings.Clone(c.Params("cid")) }

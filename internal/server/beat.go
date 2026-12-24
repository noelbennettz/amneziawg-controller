package server

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// releaseRetry is what a beat that was pushed aside is told to wait: a shorter
// gap than the installation's own interval, so a duplicate process does not
// idle for a minute.
const releaseRetry = contract.MinRetry

// enrolRetry is what the enrolling reply asks for. The installation's answer to
// a fast reply is to fall back to its configured interval, which would leave a
// freshly enrolled box waiting a minute before its first real beat.
const enrolRetry = contract.MinRetry

// refusalThrottle is how often the same source may produce a refusal event. A
// box with a revoked credential beats forever, and one event per beat would fill
// the ring with one line.
const refusalThrottle = 5 * time.Minute

// register is POST /api/register: verify, upsert, hand over work.
//
// The answer is one of: 200 with work or a credential, 204 with nothing, 401 for
// a credential that cannot be placed, 426 for a revision this build does not
// speak, 409 for an identity mismatch, 413 for a body over the limit.
func (s *Server) register(c fiber.Ctx) error {
	ip := s.clientIP(c)

	if len(c.Body()) > contract.BodyLimit {
		s.throttledEvent(ip, store.Event{Kind: store.EventBeatRefused, IP: ip, Detail: "body over the limit"})
		return fail(fiber.StatusRequestEntityTooLarge, "a beat is at most %d bytes", contract.BodyLimit)
	}

	var beat contract.ControllerBeat
	if err := json.Unmarshal(c.Body(), &beat); err != nil {
		s.throttledEvent(ip, store.Event{Kind: store.EventBeatRefused, IP: ip, Detail: "unreadable beat"})
		return fail(fiber.StatusBadRequest, "the body is not a beat")
	}

	// The body is never logged: it carries the inventory, and on an enrolling
	// beat the credential the installation is about to stop using.
	token := bearer(c.Get("Authorization"))
	if token == "" {
		s.throttledEvent(ip, store.Event{Kind: store.EventBeatRefused, IP: ip, Detail: "no credential"})
		return unauthorized()
	}

	result := s.store.ApplyBeat(beat, store.HashToken(token), ip)
	switch result.Outcome {
	case store.BeatContractTooNew:
		s.store.AddEvent(store.Event{
			Kind: store.EventContractTooNew, Installation: result.RowID, IP: ip, Detail: result.Reason,
		})
		return fail(fiber.StatusUpgradeRequired, "this panel speaks api_version %d; the installation reports a newer one", contract.APIVersion)

	case store.BeatRefused:
		// One event per source per five minutes: a revoked box beats forever,
		// and one line per beat would fill the ring with the same sentence.
		s.throttledEvent(ip, store.Event{Kind: store.EventBeatRefused, IP: ip, Detail: result.Reason})
		return unauthorized()

	case store.BeatConflict:
		return fail(fiber.StatusConflict, "this credential belongs to another installation's identity")
	}

	if result.Outcome == store.BeatEnrolled {
		// A credential appears here and nowhere else: a later reply carrying
		// one would replace the stored credential without anybody asking.
		return c.Status(fiber.StatusOK).JSON(contract.ControllerWork{
			Token:             result.Token,
			RetryAfterSeconds: enrolRetry,
		})
	}

	// Results first: they are answers to work this service already handed out,
	// and applying them before claiming more keeps the queue honest.
	for _, applied := range s.store.ApplyResults(result.RowID, beat.Results) {
		_ = applied
	}

	commands, released := s.reg.Wait(result.RowID, beat.WaitSeconds, c.Context().Done())
	if released {
		// A newer beat of this installation took the queue. Asking for a short
		// retry is what keeps the older process from idling for a whole
		// interval; a plain 204 would be read as "answered at once".
		return c.Status(fiber.StatusOK).JSON(contract.ControllerWork{RetryAfterSeconds: releaseRetry})
	}
	if len(commands) == 0 {
		return c.NoContent()
	}
	return c.Status(fiber.StatusOK).JSON(contract.ControllerWork{Commands: commands})
}

// unauthorized is the single shape of a refusal. It never says whether the
// credential is unknown, expired, revoked or malformed: the installation logs
// one line and retries either way, and the difference is not its business.
func unauthorized() error {
	return fail(fiber.StatusUnauthorized, "the credential was not accepted")
}

// bearer reads "Authorization: Bearer <token>".
func bearer(header string) string {
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

// throttle remembers the last refusal event per source.
type throttle struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// throttledEvent writes a beat-refused or login-failed event unless the same
// source produced the same kind inside the window. Login and beat failures share
// the rule because both are unauthenticated surfaces an attacker can flood.
func (s *Server) throttledEvent(source string, event store.Event) {
	if s.refusals == nil {
		return
	}
	s.refusals.mu.Lock()
	if s.refusals.last == nil {
		s.refusals.last = map[string]time.Time{}
	}
	key := source + "|" + event.Detail
	if last, ok := s.refusals.last[key]; ok && time.Since(last) < refusalThrottle {
		s.refusals.mu.Unlock()
		return
	}
	if len(s.refusals.last) > 10000 {
		s.refusals.last = map[string]time.Time{}
	}
	s.refusals.last[key] = time.Now()
	s.refusals.mu.Unlock()

	s.store.AddEvent(event)
}

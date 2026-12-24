package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/store"
)

func principalAPIView(p accounts.Principal) fiber.Map {
	perms := p.Permissions
	if perms == nil {
		perms = []string{}
	}
	ids := p.InstallationIDs
	if ids == nil {
		ids = []string{}
	}
	return fiber.Map{
		"username":          p.Username,
		"user_id":           p.UserID,
		"role":              p.Role,
		"permissions":       perms,
		"installation_ids":  ids,
		"all_installations": p.AllInstallations(),
		"builtin":           p.Builtin,
	}
}

func userAPIView(u accounts.User) fiber.Map {
	perms := u.EffectivePermissions()
	if perms == nil {
		perms = []string{}
	}
	ids := u.InstallationIDs
	if ids == nil {
		ids = []string{}
	}
	return fiber.Map{
		"id":                u.ID,
		"username":          u.Username,
		"role":              u.Role,
		"permissions":       perms,
		"installation_ids":  ids,
		"all_installations": len(u.InstallationIDs) == 0,
		"disabled":          u.Disabled,
		"created_at":        u.CreatedAt,
		"updated_at":        u.UpdatedAt,
	}
}

func (s *Server) changePasswordFor(c fiber.Ctx, principal accounts.Principal, current, next string) (fiber.Map, error) {
	user, ok := s.store.Account(principal.UserID)
	if !ok {
		return nil, fail(fiber.StatusUnauthorized, "authentication required")
	}
	budget := passwordBudgetKey(s.clientIP(c), user.ID)
	if !s.limiter.allowed(budget) {
		return nil, fail(fiber.StatusTooManyRequests, "too many failed attempts; try again later")
	}
	if verified, err := s.verifyPassword(user.PasswordHash, current); err != nil || !verified {
		s.limiter.failed(budget)
		return nil, fail(fiber.StatusForbidden, "the current password is incorrect")
	}
	s.limiter.succeeded(budget)
	if err := accounts.ValidatePassword(next); err != nil {
		return nil, fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	hash, err := HashPassword(next)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.UpdateAccount(user.ID, store.AccountUpdate{PasswordHash: &hash}, principal.Username); err != nil {
		return nil, accountError(err)
	}
	return fiber.Map{"status": "password-changed", "message": "sign in again with the new password"}, nil
}

func (s *Server) apiChangeOwnPassword(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	if principal.Builtin {
		return fail(fiber.StatusBadRequest, "the built-in operator's password is changed with CONTROLLER_PASSWORD or reset-password")
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeAPIJSON(c.Body(), &req); err != nil {
		return err
	}
	payload, err := s.changePasswordFor(c, principal, req.CurrentPassword, req.NewPassword)
	if err != nil {
		return err
	}
	return c.JSON(payload)
}

func (s *Server) apiUsersPayload() []fiber.Map {
	out := make([]fiber.Map, 0, len(s.store.Accounts())+1)
	out = append(out, fiber.Map{
		"id":                accounts.PrimaryUserID,
		"username":          s.userName(),
		"role":              accounts.RoleSuperAdmin,
		"permissions":       accounts.AllPermissions(),
		"installation_ids":  []string{},
		"all_installations": true,
		"builtin":           true,
		"disabled":          false,
	})
	for _, user := range s.store.Accounts() {
		out = append(out, userAPIView(user))
	}
	return out
}

func (s *Server) apiListUsers(c fiber.Ctx) error {
	return c.JSON(s.apiUsersPayload())
}

type apiCreateUserRequest struct {
	Username        string   `json:"username"`
	Password        string   `json:"password"`
	Role            string   `json:"role"`
	Permissions     []string `json:"permissions"`
	InstallationIDs []string `json:"installation_ids"`
	Disabled        bool     `json:"disabled"`
}

func (s *Server) createUserAPI(principal accounts.Principal, req apiCreateUserRequest) (fiber.Map, error) {
	if strings.EqualFold(req.Username, s.userName()) {
		return nil, fail(fiber.StatusConflict, "the username %q belongs to the built-in operator", req.Username)
	}
	if err := accounts.ValidatePassword(req.Password); err != nil {
		return nil, fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	ids := accounts.CleanIDs(req.InstallationIDs)
	if err := s.scopeIDsExist(ids); err != nil {
		return nil, err
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		return nil, err
	}
	user, err := s.store.CreateAccount(strings.TrimSpace(req.Username), hash, req.Role, req.Permissions, ids, req.Disabled, principal.Username)
	if err != nil {
		return nil, accountError(err)
	}
	return userAPIView(user), nil
}

func (s *Server) apiCreateUser(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	var req apiCreateUserRequest
	if err := decodeAPIJSON(c.Body(), &req); err != nil {
		return err
	}
	payload, err := s.createUserAPI(principal, req)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(payload)
}

type apiUpdateUserRequest struct {
	Username        *string   `json:"username"`
	Password        *string   `json:"password"`
	Role            *string   `json:"role"`
	Permissions     *[]string `json:"permissions"`
	InstallationIDs *[]string `json:"installation_ids"`
	Disabled        *bool     `json:"disabled"`
}

func (s *Server) updateUserAPI(principal accounts.Principal, id string, req apiUpdateUserRequest) (fiber.Map, error) {
	if id == accounts.PrimaryUserID {
		return nil, fail(fiber.StatusBadRequest, "the built-in operator is changed with CONTROLLER_PASSWORD or reset-password")
	}
	current, ok := s.store.Account(id)
	if !ok {
		return nil, fail(fiber.StatusNotFound, "no such user")
	}
	if id == principal.UserID {
		if req.Disabled != nil && *req.Disabled {
			return nil, fail(fiber.StatusBadRequest, "you cannot disable your own account")
		}
		if req.Role != nil && *req.Role != current.Role {
			return nil, fail(fiber.StatusBadRequest, "you cannot change your own role")
		}
	}
	if req.Username != nil && strings.EqualFold(*req.Username, s.userName()) && !strings.EqualFold(current.Username, s.userName()) {
		return nil, fail(fiber.StatusConflict, "the username %q belongs to the built-in operator", *req.Username)
	}
	update := store.AccountUpdate{
		Username: req.Username,
		Role:     req.Role,
		Disabled: req.Disabled,
	}
	if req.Permissions != nil {
		perms := accounts.CleanIDs(*req.Permissions)
		update.Permissions = &perms
	}
	if req.InstallationIDs != nil {
		ids := accounts.CleanIDs(*req.InstallationIDs)
		if err := s.scopeIDsExist(ids); err != nil {
			return nil, err
		}
		update.InstallationIDs = &ids
	}
	if req.Password != nil && *req.Password != "" {
		if err := accounts.ValidatePassword(*req.Password); err != nil {
			return nil, fail(fiber.StatusBadRequest, "%s", err.Error())
		}
		hash, err := HashPassword(*req.Password)
		if err != nil {
			return nil, err
		}
		update.PasswordHash = &hash
	}
	user, err := s.store.UpdateAccount(id, update, principal.Username)
	if err != nil {
		return nil, accountError(err)
	}
	return userAPIView(user), nil
}

func (s *Server) apiUpdateUser(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	id := strings.Clone(c.Params("id"))
	var req apiUpdateUserRequest
	if len(c.Body()) > 0 {
		if err := decodeAPIJSON(c.Body(), &req); err != nil {
			return err
		}
	}
	payload, err := s.updateUserAPI(principal, id, req)
	if err != nil {
		return err
	}
	return c.JSON(payload)
}

func (s *Server) deleteUserAPI(principal accounts.Principal, id string) (fiber.Map, error) {
	if id == principal.UserID {
		return nil, fail(fiber.StatusBadRequest, "you cannot delete your own account")
	}
	if err := s.store.DeleteAccount(id, principal.Username); err != nil {
		return nil, accountError(err)
	}
	return fiber.Map{"status": "deleted", "message": "user " + id + " deleted"}, nil
}

func (s *Server) apiDeleteUser(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	payload, err := s.deleteUserAPI(principal, strings.Clone(c.Params("id")))
	if err != nil {
		return err
	}
	return c.JSON(payload)
}

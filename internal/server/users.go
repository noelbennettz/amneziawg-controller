package server

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/store"
)

// roleOptions is the role list the account forms offer, in display order.
var roleOptions = []roleOption{
	{Value: accounts.RoleSuperAdmin, Label: "Super administrator"},
	{Value: accounts.RoleFeature, Label: "Selected functions"},
	{Value: accounts.RoleServerAdmin, Label: "Server administrator"},
	{Value: accounts.RoleServerConfig, Label: "Selected server configurations"},
	{Value: accounts.RoleViewer, Label: "View only"},
}

// permissionGroups is the custom-account permission list, grouped for the
// form. users.manage is deliberately absent: it never leaves super_admin.
var permissionGroups = []permGroup{
	{Label: "Fleet and installations", Items: []permOption{
		{Key: accounts.PermFleetView, Label: "View the fleet and installations"},
		{Key: accounts.PermInstallationsRename, Label: "Rename installations"},
		{Key: accounts.PermInstallationsDelete, Label: "Remove installations"},
	}},
	{Label: "Servers and clients", Items: []permOption{
		{Key: accounts.PermServersCreate, Label: "Create and import servers"},
		{Key: accounts.PermServersUpdate, Label: "Start, stop and edit servers"},
		{Key: accounts.PermServersDelete, Label: "Delete servers"},
		{Key: accounts.PermClientsManage, Label: "Manage clients"},
		{Key: accounts.PermCommandsRead, Label: "Read server and client data"},
	}},
	{Label: "Join keys and events", Items: []permOption{
		{Key: accounts.PermKeysView, Label: "View join keys"},
		{Key: accounts.PermKeysIssue, Label: "Issue join keys and rotate installations"},
		{Key: accounts.PermKeysRevoke, Label: "Revoke join keys"},
		{Key: accounts.PermEventsView, Label: "View events"},
	}},
}

type roleOption struct {
	Value string
	Label string
}

type permOption struct {
	Key   string
	Label string
}

type permGroup struct {
	Label string
	Items []permOption
}

type scopeOption struct {
	ID   string
	Name string
}

type accountView struct {
	ID               string
	Username         string
	Role             string
	RoleLabel        string
	Permissions      map[string]bool
	Installations    map[string]bool
	Disabled         bool
	Builtin          bool
	Self             bool
	AllInstallations bool
	ScopeCount       int
}

type accountForm struct {
	Action        string
	Title         string
	Submit        string
	Account       *accountView
	Roles         []roleOption
	Groups        []permGroup
	Installations []scopeOption
	CSRF          string
}

func roleLabel(role string) string {
	for _, option := range roleOptions {
		if option.Value == role {
			return option.Label
		}
	}
	return role
}

func (s *Server) accountViewOf(user accounts.User, selfID string) accountView {
	perms := make(map[string]bool, len(permissionKeys))
	for _, p := range permissionKeys {
		perms[p] = false
	}
	if user.Role == accounts.RoleFeature {
		for _, p := range user.EffectivePermissions() {
			perms[p] = true
		}
	}
	ids := make(map[string]bool, len(user.InstallationIDs))
	for _, id := range user.InstallationIDs {
		ids[id] = true
	}
	return accountView{
		ID:               user.ID,
		Username:         user.Username,
		Role:             user.Role,
		RoleLabel:        roleLabel(user.Role),
		Permissions:      perms,
		Installations:    ids,
		Disabled:         user.Disabled,
		Self:             user.ID == selfID,
		AllInstallations: len(user.InstallationIDs) == 0,
		ScopeCount:       len(user.InstallationIDs),
	}
}

var permissionKeys = func() []string {
	out := []string{}
	for _, group := range permissionGroups {
		for _, item := range group.Items {
			out = append(out, item.Key)
		}
	}
	return out
}()

func (s *Server) scopeOptions() []scopeOption {
	rows := s.store.Installations()
	out := make([]scopeOption, 0, len(rows))
	for _, row := range rows {
		out = append(out, scopeOption{ID: row.ID, Name: row.Name + " · " + shortID(row.ID)})
	}
	return out
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (s *Server) buildsAccountForms(data *view, principal accounts.Principal) {
	options := s.scopeOptions()
	base := accountForm{
		Roles:         roleOptions,
		Groups:        permissionGroups,
		Installations: options,
		CSRF:          data.CSRF,
	}
	builtin := accountView{
		ID:               accounts.PrimaryUserID,
		Username:         s.userName(),
		Role:             accounts.RoleSuperAdmin,
		RoleLabel:        roleLabel(accounts.RoleSuperAdmin),
		AllInstallations: true,
		Builtin:          true,
	}
	data.Accounts = append(data.Accounts, builtin)
	for _, user := range s.store.Accounts() {
		view := s.accountViewOf(user, principal.UserID)
		data.Accounts = append(data.Accounts, view)
		// The built-in row is read-only and a managed account edits itself on
		// /account; every other managed row gets a target-panel edit form.
		if view.Self {
			continue
		}
		form := base
		form.Action = "/users/" + user.ID
		form.Title = "Edit user"
		form.Submit = "Save"
		copyView := view
		form.Account = &copyView
		data.EditAccountForms = append(data.EditAccountForms, form)
	}
	form := base
	form.Action = "/users"
	form.Title = "New user"
	form.Submit = "Create user"
	data.NewAccountForm = form
}

func (s *Server) usersPage(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Users")
	data.Content = "users"
	data.Nav = "users"
	s.buildsAccountForms(&data, principal)
	return c.Type("html").SendString(s.render(data))
}

// formChecked returns the suffixes of every checked box whose field name
// carries prefix (permission_<key>, scope_<id>). Each box has a name of its
// own so the form audit can keep checking names are unique; the suffix is the
// permission key or installation id. Everything is cloned: fasthttp's buffers
// are reused after the handler returns and these strings outlive the request.
func formChecked(c fiber.Ctx, prefix string) []string {
	out := []string{}
	for key, value := range c.Request().PostArgs().All() {
		name := string(key)
		if strings.HasPrefix(name, prefix) && len(value) > 0 {
			suffix := strings.TrimSpace(strings.TrimPrefix(name, prefix))
			if suffix != "" {
				out = append(out, strings.Clone(suffix))
			}
		}
	}
	return out
}

// scopeIDsExist refuses a scope naming an installation this panel does not
// hold; the store validates shape, only the server knows the rows.
func (s *Server) scopeIDsExist(ids []string) error {
	for _, id := range ids {
		if _, ok := s.store.Installation(id); !ok {
			return fail(fiber.StatusBadRequest, "no such installation %q in the account scope", id)
		}
	}
	return nil
}

func (s *Server) createUser(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	username := strings.Clone(strings.TrimSpace(c.FormValue("username")))
	if strings.EqualFold(username, s.userName()) {
		return fail(fiber.StatusConflict, "the username %q belongs to the built-in operator", username)
	}
	password := c.FormValue("password")
	if err := accounts.ValidatePassword(password); err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	ids := formChecked(c, "scope_")
	if err := s.scopeIDsExist(ids); err != nil {
		return err
	}
	_, err = s.store.CreateAccount(
		username, hash,
		strings.Clone(c.FormValue("role")),
		formChecked(c, "permission_"),
		ids,
		c.FormValue("disabled") != "",
		principal.Username,
	)
	if err != nil {
		return accountError(err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/users")
}

func (s *Server) updateUser(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	id := strings.Clone(c.Params("id"))
	if id == accounts.PrimaryUserID {
		return fail(fiber.StatusBadRequest, "the built-in operator is changed with CONTROLLER_PASSWORD or reset-password")
	}
	current, ok := s.store.Account(id)
	if !ok {
		return fail(fiber.StatusNotFound, "no such user")
	}
	username := strings.Clone(strings.TrimSpace(c.FormValue("username")))
	role := strings.Clone(c.FormValue("role"))
	disabled := c.FormValue("disabled") != ""
	if id == principal.UserID {
		if disabled {
			return fail(fiber.StatusBadRequest, "you cannot disable your own account")
		}
		if role != current.Role {
			return fail(fiber.StatusBadRequest, "you cannot change your own role")
		}
	}
	if strings.EqualFold(username, s.userName()) && !strings.EqualFold(current.Username, s.userName()) {
		return fail(fiber.StatusConflict, "the username %q belongs to the built-in operator", username)
	}
	perms := formChecked(c, "permission_")
	ids := formChecked(c, "scope_")
	if err := s.scopeIDsExist(ids); err != nil {
		return err
	}
	update := store.AccountUpdate{
		Username:        &username,
		Role:            &role,
		Disabled:        &disabled,
		Permissions:     &perms,
		InstallationIDs: &ids,
	}
	if password := c.FormValue("password"); password != "" {
		if err := accounts.ValidatePassword(password); err != nil {
			return fail(fiber.StatusBadRequest, "%s", err.Error())
		}
		hash, err := HashPassword(password)
		if err != nil {
			return err
		}
		update.PasswordHash = &hash
	}
	if _, err := s.store.UpdateAccount(id, update, principal.Username); err != nil {
		return accountError(err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/users")
}

func (s *Server) deleteUser(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	id := strings.Clone(c.Params("id"))
	if id == principal.UserID {
		return fail(fiber.StatusBadRequest, "you cannot delete your own account")
	}
	if err := s.store.DeleteAccount(id, principal.Username); err != nil {
		return accountError(err)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/users")
}

func (s *Server) accountPage(c fiber.Ctx) error {
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Account")
	data.Content = "account"
	data.Nav = "account"
	return c.Type("html").SendString(s.render(data))
}

func (s *Server) changeOwnPassword(c fiber.Ctx) error {
	principal, _ := s.principal(c)
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	if principal.Builtin {
		return fail(fiber.StatusBadRequest, "the built-in operator's password is changed with CONTROLLER_PASSWORD or reset-password")
	}
	user, ok := s.store.Account(principal.UserID)
	if !ok {
		return fail(fiber.StatusUnauthorized, "sign in first")
	}
	budget := passwordBudgetKey(s.clientIP(c), user.ID)
	if !s.limiter.allowed(budget) {
		return fail(fiber.StatusTooManyRequests, "too many failed attempts; try again later")
	}
	if verified, err := s.verifyPassword(user.PasswordHash, c.FormValue("current_password")); err != nil || !verified {
		s.limiter.failed(budget)
		return fail(fiber.StatusForbidden, "the current password is incorrect")
	}
	s.limiter.succeeded(budget)
	password := c.FormValue("new_password")
	if err := accounts.ValidatePassword(password); err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	if password != c.FormValue("confirm") {
		return fail(fiber.StatusBadRequest, "the two entries do not match")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := s.store.UpdateAccount(user.ID, store.AccountUpdate{PasswordHash: &hash}, principal.Username); err != nil {
		return accountError(err)
	}
	s.clearSession(c)
	return c.Redirect().Status(fiber.StatusSeeOther).To("/login?changed=1")
}

// accountError maps the account validators' sentinel errors to status codes.
func accountError(err error) error {
	switch {
	case errors.Is(err, accounts.ErrConflict):
		return fail(fiber.StatusConflict, "%s", err.Error())
	case errors.Is(err, accounts.ErrInvalid):
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	case errors.Is(err, accounts.ErrNotFound):
		return fail(fiber.StatusNotFound, "%s", err.Error())
	default:
		return err
	}
}

// verifyLogin checks a username/password pair against the built-in operator
// first and then the managed accounts. A disabled account still runs the hash
// verification, so it costs the same as an active one, and is then refused.
func (s *Server) verifyLogin(username, password string) (accounts.Principal, bool) {
	operator := s.store.Operator()
	if subtleEqual(username, s.userName()) {
		if operator.PasswordHash == "" {
			return accounts.Principal{}, false
		}
		if verified, err := s.verifyPassword(operator.PasswordHash, password); err == nil && verified {
			principal := accounts.BuiltinPrincipal(username)
			principal.SessionVersion = operator.SessionVersion
			return principal, true
		}
		return accounts.Principal{}, false
	}
	if user, ok := s.store.AccountByName(username); ok {
		verified, err := s.verifyPassword(user.PasswordHash, password)
		if err != nil || !verified || user.Disabled {
			return accounts.Principal{}, false
		}
		return user.Principal(), true
	}
	// Unknown names still spend one standard-cost derivation against a dummy
	// hash, so response time matches a managed account and does not tell a
	// guesser which names exist.
	if s.dummyHash != "" {
		_, _ = s.verifyPassword(s.dummyHash, password)
	} else if operator.PasswordHash != "" {
		_, _ = s.verifyPassword(operator.PasswordHash, password)
	}
	return accounts.Principal{}, false
}

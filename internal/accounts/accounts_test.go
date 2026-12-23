package accounts

import (
	"slices"
	"strings"
	"testing"
)

func TestRolePresetsAndPrerequisites(t *testing.T) {
	all := AllPermissions()
	if len(all) != 13 || !slices.Contains(all, PermUsersManage) || slices.Contains(all, PermCommandsRun) || !slices.Contains(all, PermKeysIssue) {
		t.Fatalf("catalogue = %v", all)
	}
	if got := PermissionsFor(RoleSuperAdmin, nil); len(got) != len(all) {
		t.Errorf("super_admin has %d permissions, want %d", len(got), len(all))
	}
	// A selected-function account never gets users.manage, and gets the
	// prerequisite pages its chosen functions need.
	got := PermissionsFor(RoleFeature, append([]string{PermUsersManage, PermKeysIssue, PermClientsManage}, all...))
	if slices.Contains(got, PermUsersManage) {
		t.Errorf("feature account gained users.manage: %v", got)
	}
	for _, want := range []string{PermFleetView, PermKeysView, PermKeysIssue, PermClientsManage, PermCommandsRead} {
		if !slices.Contains(got, want) {
			t.Errorf("normalised feature permissions %v lack %q", got, want)
		}
	}
	// A feature list of only keys.issue still gets the fleet landing and keys page.
	keysOnly := PermissionsFor(RoleFeature, []string{PermKeysIssue})
	for _, want := range []string{PermFleetView, PermKeysView, PermKeysIssue} {
		if !slices.Contains(keysOnly, want) {
			t.Errorf("keys-only feature permissions %v lack %q", keysOnly, want)
		}
	}
	if got := PermissionsFor(RoleFeature, []string{PermUsersManage, "made.up"}); got != nil {
		t.Errorf("forbidden-only custom list produced %v, want nil", got)
	}
	// A stored feature account that still carries the retired console
	// permission keeps its reads instead of failing validation or losing access.
	legacy := PermissionsFor(RoleFeature, []string{PermCommandsRun})
	if !slices.Contains(legacy, PermCommandsRead) || slices.Contains(legacy, PermCommandsRun) || !slices.Contains(legacy, PermFleetView) {
		t.Errorf("legacy commands.run normalised to %v, want fleet.view + commands.read", legacy)
	}

	for name, role := range map[string]string{"server_admin": RoleServerAdmin, "server_config": RoleServerConfig, "viewer": RoleViewer} {
		perms := PermissionsFor(role, []string{PermUsersManage, PermServersCreate, PermKeysIssue})
		if !slices.Contains(perms, PermFleetView) || slices.Contains(perms, PermUsersManage) {
			t.Errorf("%s permissions = %v", name, perms)
		}
	}
	admin := PermissionsFor(RoleServerAdmin, nil)
	for _, want := range []string{PermInstallationsRename, PermInstallationsDelete, PermServersCreate, PermServersDelete, PermClientsManage, PermCommandsRead} {
		if !slices.Contains(admin, want) {
			t.Errorf("server_admin lacks %q: %v", want, admin)
		}
	}
	for _, forbidden := range []string{PermKeysView, PermKeysIssue, PermKeysRevoke, PermEventsView, PermUsersManage} {
		if slices.Contains(admin, forbidden) {
			t.Errorf("server_admin gained %q: %v", forbidden, admin)
		}
	}
	config := PermissionsFor(RoleServerConfig, nil)
	for _, forbidden := range []string{PermServersCreate, PermServersDelete, PermInstallationsRename, PermInstallationsDelete, PermKeysIssue, PermEventsView, PermUsersManage} {
		if slices.Contains(config, forbidden) {
			t.Errorf("server_config gained %q: %v", forbidden, config)
		}
	}
	for _, want := range []string{PermServersUpdate, PermClientsManage, PermCommandsRead} {
		if !slices.Contains(config, want) {
			t.Errorf("server_config lacks %q: %v", want, config)
		}
	}
	viewer := PermissionsFor(RoleViewer, nil)
	if !slices.Contains(viewer, PermKeysView) || !slices.Contains(viewer, PermEventsView) || !slices.Contains(viewer, PermCommandsRead) {
		t.Errorf("viewer permissions = %v", viewer)
	}
	for _, p := range viewer {
		if !strings.HasSuffix(p, ".view") && p != PermCommandsRead {
			t.Errorf("viewer carries a write permission %q", p)
		}
	}
}

func TestValidation(t *testing.T) {
	base := User{ID: "acct-1", Username: "alice", PasswordHash: "hash", Role: RoleViewer}

	super := base
	super.Role = RoleSuperAdmin
	super.Permissions = []string{PermServersCreate}
	super.InstallationIDs = []string{"row"}
	if err := ValidateStored(&super); err != nil {
		t.Fatalf("valid super: %v", err)
	}
	if super.Permissions != nil || super.InstallationIDs != nil {
		t.Errorf("super kept custom fields: %+v", super)
	}

	bad := []User{
		{ID: "", Username: "a", PasswordHash: "h", Role: RoleViewer},
		{ID: PrimaryUserID, Username: "a", PasswordHash: "h", Role: RoleViewer},
		{ID: "x", Username: "a b", PasswordHash: "h", Role: RoleViewer},
		{ID: "x", Username: "a:b", PasswordHash: "h", Role: RoleViewer},
		{ID: "x", Username: "a|b", PasswordHash: "h", Role: RoleViewer},
		{ID: "x", Username: "a", PasswordHash: "", Role: RoleViewer},
		{ID: "x", Username: "a", PasswordHash: "h", Role: "root"},
		{ID: "x", Username: "a", PasswordHash: "h", Role: RoleFeature},
		{ID: "x", Username: "a", PasswordHash: "h", Role: RoleFeature, Permissions: []string{PermUsersManage}},
		{ID: "x", Username: "a", PasswordHash: "h", Role: RoleServerConfig},
		{ID: "x", Username: "a", PasswordHash: "h", Role: RoleViewer, InstallationIDs: []string{"a", "a"}},
		{ID: "x", Username: "a", PasswordHash: "h", Role: RoleViewer, InstallationIDs: []string{"a b"}},
	}
	for i, u := range bad {
		if err := ValidateStored(&u); err == nil {
			t.Errorf("bad case %d was accepted: %+v", i, u)
		}
	}

	ok := base
	ok.Role = RoleFeature
	ok.Permissions = []string{PermClientsManage}
	ok.InstallationIDs = []string{"row-1"}
	if err := ValidateStored(&ok); err != nil {
		t.Fatalf("valid feature: %v", err)
	}
	if !slices.Contains(ok.Permissions, PermFleetView) {
		t.Errorf("stored feature permissions were not normalised: %v", ok.Permissions)
	}
	if ok.SessionVersion != 1 {
		t.Errorf("zero session version = %d, want 1", ok.SessionVersion)
	}

	// Whole-list validation: duplicate usernames regardless of case, duplicate ids,
	// and a generation floor equal to the highest version.
	u1 := base
	u1.SessionVersion = 4
	u2 := base
	u2.ID = "acct-2"
	u2.Username = "ALICE"
	u2.SessionVersion = 9
	if _, err := ValidateUsers([]User{u1, u2}); err == nil {
		t.Error("duplicate username differing only in case was accepted")
	}
	u2.Username = "bob"
	u2.ID = u1.ID
	if _, err := ValidateUsers([]User{u1, u2}); err == nil {
		t.Error("duplicate account id was accepted")
	}
	u2.ID = "acct-2"
	gen, err := ValidateUsers([]User{u1, u2})
	if err != nil || gen != 9 {
		t.Errorf("ValidateUsers generation = %d, err=%v, want 9", gen, err)
	}
}

func TestPasswordsAndScopeCleaning(t *testing.T) {
	for _, good := range []string{"twelve chars", "a much longer password"} {
		if err := ValidatePassword(good); err != nil {
			t.Errorf("ValidatePassword(%q) = %v", good, err)
		}
	}
	for _, bad := range []string{"short", "changeme", strings.Repeat("x", MaxPasswordLength+1)} {
		if err := ValidatePassword(bad); err == nil {
			t.Errorf("ValidatePassword accepted %q", bad)
		}
	}
	if got := CleanIDs([]string{" a ", "", "a", "b"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("CleanIDs = %v, want [a b]", got)
	}

	user := User{ID: "acct", Username: "bob", Role: RoleServerConfig, InstallationIDs: []string{"row-1"}}
	p := user.Principal()
	if p.AllInstallations() || !p.CanAccessInstallation("row-1") || p.CanAccessInstallation("row-2") {
		t.Errorf("scoped principal = %+v", p)
	}
	builtin := BuiltinPrincipal("admin")
	if !builtin.AllInstallations() || !builtin.Has(PermUsersManage) || !builtin.Builtin {
		t.Errorf("builtin principal = %+v", builtin)
	}
}

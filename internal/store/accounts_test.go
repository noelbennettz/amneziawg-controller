package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"amneziawg-controller/internal/accounts"
)

func TestAccountsPersistAndAdvanceSessionVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	created, err := st.CreateAccount("alice", "hash-a", accounts.RoleFeature, []string{accounts.PermClientsManage}, []string{"row-1"}, false, "admin")
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if created.ID == "" || created.ID == accounts.PrimaryUserID || created.SessionVersion != 1 {
		t.Errorf("created account = %+v", created)
	}
	if !slices.Contains(created.Permissions, accounts.PermFleetView) || !slices.Contains(created.Permissions, accounts.PermClientsManage) {
		t.Errorf("created permissions = %v, want normalised", created.Permissions)
	}
	if got := created.EffectivePermissions(); !slices.Contains(got, accounts.PermFleetView) {
		t.Errorf("EffectivePermissions = %v", got)
	}
	if _, ok := st.AccountByName("alice"); !ok {
		t.Error("AccountByName did not find alice")
	}
	if _, ok := st.AccountByName("ALICE"); ok {
		t.Error("AccountByName matched case-insensitively; logins are exact")
	}

	// Duplicate names are refused regardless of case; bad shape is refused.
	if _, err := st.CreateAccount("ALICE", "hash", accounts.RoleViewer, nil, nil, false, "admin"); !errors.Is(err, accounts.ErrConflict) {
		t.Errorf("duplicate error = %v, want ErrConflict", err)
	}
	if _, err := st.CreateAccount("bob", "hash", accounts.RoleServerConfig, nil, nil, false, "admin"); !errors.Is(err, accounts.ErrInvalid) {
		t.Errorf("server_config without scope error = %v, want ErrInvalid", err)
	}
	if _, err := st.CreateAccount("bad name", "hash", accounts.RoleViewer, nil, nil, false, "admin"); !errors.Is(err, accounts.ErrInvalid) {
		t.Errorf("bad username error = %v, want ErrInvalid", err)
	}
	if _, err := st.CreateAccount("badrole", "hash", "root", nil, nil, false, "admin"); !errors.Is(err, accounts.ErrInvalid) {
		t.Errorf("bad role error = %v, want ErrInvalid", err)
	}

	// Super administrators keep no custom permissions or scope.
	super, err := st.CreateAccount("root2", "hash-r", accounts.RoleSuperAdmin, []string{accounts.PermServersCreate}, []string{"row-1"}, false, "admin")
	if err != nil {
		t.Fatalf("create super: %v", err)
	}
	if super.Permissions != nil || super.InstallationIDs != nil {
		t.Errorf("super stored custom fields: %+v", super)
	}

	// Updating advances the global version, even for the same fields.
	newRole := accounts.RoleServerConfig
	newIDs := []string{"row-2", "row-3"}
	newHash := "hash-b"
	newPerms := []string{accounts.PermServersCreate} // ignored for a non-feature role
	updated, err := st.UpdateAccount(created.ID, AccountUpdate{
		Role: &newRole, InstallationIDs: &newIDs, PasswordHash: &newHash, Permissions: &newPerms,
	}, "admin")
	if err != nil {
		t.Fatalf("UpdateAccount: %v", err)
	}
	if updated.SessionVersion <= super.SessionVersion {
		t.Errorf("updated version = %d, want above the previous accounts (%d)", updated.SessionVersion, super.SessionVersion)
	}
	if updated.Role != accounts.RoleServerConfig || updated.PasswordHash != newHash || !slices.Equal(updated.InstallationIDs, newIDs) || updated.Permissions != nil {
		t.Errorf("updated account = %+v", updated)
	}

	// Role changes into feature require a chosen permission list; switching
	// away from feature clears the stale one.
	feature := accounts.RoleFeature
	if _, err := st.UpdateAccount(created.ID, AccountUpdate{Role: &feature}, "admin"); !errors.Is(err, accounts.ErrInvalid) {
		t.Errorf("feature without permissions error = %v, want ErrInvalid", err)
	}
	perms := []string{accounts.PermCommandsRead}
	updated, err = st.UpdateAccount(created.ID, AccountUpdate{Role: &feature, Permissions: &perms}, "admin")
	if err != nil || !slices.Contains(updated.Permissions, accounts.PermCommandsRead) {
		t.Errorf("feature update = %+v, err=%v", updated, err)
	}
	if _, err := st.UpdateAccount(created.ID, AccountUpdate{Role: &newRole}, "admin"); err != nil {
		t.Fatalf("back to server_config: %v", err)
	}

	// Editing the built-in id is refused, and a missing id is ErrNotFound.
	if _, err := st.UpdateAccount(accounts.PrimaryUserID, AccountUpdate{}, "admin"); !errors.Is(err, accounts.ErrInvalid) {
		t.Errorf("primary update error = %v, want ErrInvalid", err)
	}
	missing := "no-such-id"
	if _, err := st.UpdateAccount(missing, AccountUpdate{}, "admin"); !errors.Is(err, accounts.ErrNotFound) {
		t.Errorf("missing update error = %v, want ErrNotFound", err)
	}

	// Deleting and recreating the same name must not reuse a version or id.
	if err := st.DeleteAccount(created.ID, "admin"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if err := st.DeleteAccount(created.ID, "admin"); !errors.Is(err, accounts.ErrNotFound) {
		t.Errorf("second delete error = %v, want ErrNotFound", err)
	}
	recreated, err := st.CreateAccount("alice", "hash-c", accounts.RoleViewer, nil, nil, false, "admin")
	if err != nil {
		t.Fatalf("recreate: %v", err)
	}
	if recreated.SessionVersion <= updated.SessionVersion || recreated.ID == created.ID {
		t.Errorf("recreated account = %+v, want a new id and version above %d", recreated, updated.SessionVersion)
	}

	// Copies handed out own their slices.
	list := st.Accounts()
	list[0].InstallationIDs = append(list[0].InstallationIDs, "tamper")
	if again := st.Accounts(); slices.Contains(again[0].InstallationIDs, "tamper") {
		t.Error("Accounts returned a slice aliasing the stored account")
	}

	// Events name the actor and the action, never a hash.
	events := st.Events(20)
	var createdEvent, deletedEvent bool
	for _, event := range events {
		if event.Kind == EventAccountCreated && event.Actor == "admin" && event.Detail == "alice (feature)" {
			createdEvent = true
		}
		if event.Kind == EventAccountDeleted && event.Detail == "alice" {
			deletedEvent = true
		}
		if event.Detail == "hash-a" || event.Detail == "hash-b" {
			t.Errorf("an event carries a password hash: %+v", event)
		}
	}
	if !createdEvent || !deletedEvent {
		t.Errorf("account events missing: %+v", events)
	}

	// A flushed document reopens with the accounts and generation intact.
	st.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Schema            int             `json:"schema"`
		AccountGeneration uint64          `json:"account_generation"`
		Accounts          []accounts.User `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != schemaVersion || doc.AccountGeneration < recreated.SessionVersion || len(doc.Accounts) != 2 {
		t.Errorf("saved document schema=%d generation=%d accounts=%d", doc.Schema, doc.AccountGeneration, len(doc.Accounts))
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if got := reopened.Accounts(); len(got) != 2 || got[0].Username != "root2" || got[1].Username != "alice" {
		t.Errorf("reopened accounts = %+v", got)
	}
	next, err := reopened.CreateAccount("carol", "hash-d", accounts.RoleViewer, nil, nil, false, "admin")
	if err != nil {
		t.Fatalf("create after reopen: %v", err)
	}
	if next.SessionVersion <= recreated.SessionVersion {
		t.Errorf("generation restarted after reopen: %d <= %d", next.SessionVersion, recreated.SessionVersion)
	}
}

func TestOpenRefusesABrokenAccountList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"schema":2,"accounts":[{"id":"a","username":"alice","password_hash":"h","role":"root"}]}`)
	if _, err := Open(path); err == nil {
		t.Error("Open accepted an unknown role")
	}

	write(`{"schema":2,"accounts":[{"id":"a","username":"alice","password_hash":"h","role":"viewer"},{"id":"b","username":"ALICE","password_hash":"h","role":"viewer"}]}`)
	if _, err := Open(path); err == nil {
		t.Error("Open accepted a duplicate username")
	}

	write(`{"schema":2,"accounts":[{"id":"a","username":"alice","password_hash":"h","role":"feature","permissions":["users.manage"]}]}`)
	if _, err := Open(path); err == nil {
		t.Error("Open accepted users.manage on a feature account")
	}

	write(`{"schema":99,"accounts":[]}`)
	if _, err := Open(path); err == nil {
		t.Error("Open accepted a newer schema")
	}

	// An old schema-1 document (no accounts key) still opens and is upgraded
	// in memory.
	write(`{"schema":1,"operator":{"user":"admin","password_hash":"h"}}`)
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open schema 1: %v", err)
	}
	defer st.Close()
	if len(st.Accounts()) != 0 {
		t.Errorf("schema 1 opened with accounts: %+v", st.Accounts())
	}
	first, err := st.CreateAccount("first", "hash", accounts.RoleViewer, nil, nil, false, "admin")
	if err != nil {
		t.Fatalf("create on upgraded store: %v", err)
	}
	if first.SessionVersion != 1 {
		t.Errorf("first version after upgrade = %d, want 1", first.SessionVersion)
	}
}

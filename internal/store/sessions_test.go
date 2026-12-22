package store

import (
	"testing"
	"time"
)

func sessionExpiry() time.Time { return time.Now().Add(time.Hour) }

// A session belongs to a person, not to a name: once the user is deleted the
// cookie must be dead for good, including when somebody else is later created
// under the same username.
func TestSessionDoesNotOutliveItsUserOrPassToANewOneWithTheSameName(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.CreateUser("admin", "h", RoleGlobal, Reach{}); err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateUser("alice", "h", RoleGlobal, Reach{})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("old-token", a, sessionExpiry()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := st.DeleteUser(a); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, err := st.CreateUser("alice", "h", RoleGlobal, Reach{}); err != nil {
		t.Fatal(err)
	}

	if _, found, err := st.LookupSession("old-token"); err != nil || found {
		t.Fatalf("LookupSession after the user was deleted and the name reused = found %t, err %v; want no session", found, err)
	}
}

// Renaming a user must not detach the sessions they already have.
func TestSessionsFollowTheUserThroughARename(t *testing.T) {
	st := openTestStore(t)
	id, err := st.CreateUser("alice", "h", RoleGlobal, Reach{})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("one", id, sessionExpiry()); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("two", id, sessionExpiry()); err != nil {
		t.Fatal(err)
	}

	if err := st.UpdateUser(id, "alicia", "h", ""); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}

	for _, token := range []string{"one", "two"} {
		row, found, err := st.LookupSession(token)
		if err != nil || !found {
			t.Fatalf("session %q after the rename = found %t, err %v; want it kept", token, found, err)
		}
		if row.UserID != id {
			t.Errorf("session %q belongs to user %d after the rename, want %d", token, row.UserID, id)
		}
		if u, err := st.GetUser(row.UserID); err != nil || u.Username != "alicia" {
			t.Errorf("session %q resolves to %q (%v) after the rename, want alicia", token, u.Username, err)
		}
	}
}

// A password change signs out the other sessions of the person who changed it,
// not of anyone else.
func TestDeleteOtherSessionsTouchesOnlyThatUsersSessions(t *testing.T) {
	st := openTestStore(t)
	ids := map[string]int64{}
	for _, name := range []string{"alice", "bob"} {
		id, err := st.CreateUser(name, "h", RoleGlobal, Reach{})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	for token, name := range map[string]string{"alice-1": "alice", "bob-1": "bob", "bob-2": "bob"} {
		if err := st.CreateSession(token, ids[name], sessionExpiry()); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.DeleteOtherSessions(ids["bob"], "bob-1"); err != nil {
		t.Fatalf("DeleteOtherSessions: %v", err)
	}

	for token, want := range map[string]bool{"alice-1": true, "bob-1": true, "bob-2": false} {
		if _, found, _ := st.LookupSession(token); found != want {
			t.Errorf("session %q present = %t, want %t", token, found, want)
		}
	}
}

// Setting somebody's password from the user form ends all of their sessions.
func TestDeleteUserSessionsTouchesOnlyThatUser(t *testing.T) {
	st := openTestStore(t)
	alice, _ := st.CreateUser("alice", "h", RoleGlobal, Reach{})
	bob, _ := st.CreateUser("bob", "h", RoleGlobal, Reach{})
	for token, id := range map[string]int64{"alice-1": alice, "bob-1": bob, "bob-2": bob} {
		if err := st.CreateSession(token, id, sessionExpiry()); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.DeleteUserSessions(bob); err != nil {
		t.Fatalf("DeleteUserSessions: %v", err)
	}

	for token, want := range map[string]bool{"alice-1": true, "bob-1": false, "bob-2": false} {
		if _, found, _ := st.LookupSession(token); found != want {
			t.Errorf("session %q present = %t, want %t", token, found, want)
		}
	}
}

// ChangePassword sets the password, ends every session of that user, issues
// the one the browser keeps and removes the reset links - all of it or none:
// a failure leaves the old password and its sessions in place (RV-M2).
func TestChangePasswordIsOneTransaction(t *testing.T) {
	st := openTestStore(t)
	u, _ := st.CreateUser("alice", "old", RoleGlobal, Reach{})
	other, _ := st.CreateUser("bob", "bob", RoleGlobal, Reach{})
	for token, id := range map[string]int64{"alice-1": u, "alice-2": u, "bob-1": other} {
		if err := st.CreateSession(token, id, sessionExpiry()); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateUserLink("reset-1", u, LinkReset, "", time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.ChangePassword(u, "new", "alice-new", sessionExpiry()); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	got, _ := st.GetUser(u)
	if got.PasswordHash != "new" {
		t.Errorf("password = %q", got.PasswordHash)
	}
	for token, want := range map[string]bool{"alice-1": false, "alice-2": false, "alice-new": true, "bob-1": true} {
		if _, found, _ := st.LookupSession(token); found != want {
			t.Errorf("session %q present = %t, want %t", token, found, want)
		}
	}
	if _, err := st.PeekUserLink("reset-1", LinkReset, time.Now()); err != ErrNoLink {
		t.Errorf("a reset link survived the password change: %v", err)
	}

	// The same token hash of another user's row makes the insert fail, after
	// the deletes: nothing of the change may stay.
	if err := st.ChangePassword(other, "bob-new", "alice-new", sessionExpiry()); err == nil {
		t.Fatal("a duplicate session hash was accepted")
	}
	if got, _ := st.GetUser(other); got.PasswordHash != "bob" {
		t.Errorf("a failed change kept the new password %q", got.PasswordHash)
	}
	if _, found, _ := st.LookupSession("bob-1"); !found {
		t.Error("a failed change ended the user's session")
	}
}

// A session cannot be written for a user that does not exist.
func TestCreateSessionRefusesAMissingUser(t *testing.T) {
	st := openTestStore(t)
	if err := st.CreateSession("orphan", 42, sessionExpiry()); err == nil {
		t.Fatal("CreateSession for a missing user succeeded")
	}
}

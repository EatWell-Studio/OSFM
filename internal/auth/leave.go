package auth

import (
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/store"
)

// Leaving the circle (D9, M2-Q10): the parts of it that concern signing in. The route and the rest of what leaving does
// (the recommendations, the profile, the audit entry) are internal/api's (leave.go); it calls [DeleteSignInData] in its
// transaction and sets members.left_at, after which the members hook of [Bind] ends the member's sessions and revokes
// their unused invites.
//
// A member who is no longer in the circle, whether they left by themselves or a maintainer removed them (D7), is named
// to maintainers only (M2-Q10: their main name stays for the member list, the invite tree and the list of all
// invites); [CanSignIn] tells who is still in the circle.

// AuditLeave: a member left the circle (actor and target: the member; details: recommendations, what they chose for
// their recommendations — "delete" or "keep").
const AuditLeave = "members.leave"

// DeleteSignInData deletes everything member could sign in, re-verify or recover with: all their credentials
// (passwords with their TOTP secrets, passkeys), their recovery codes and the reset links made for them, and clears
// their passkey user handle (a passkey left on a device then names nobody). It runs in the caller's transaction (tx).
// Sessions are not touched here: setting left_at ends them (see [Bind]).
func DeleteSignInData(tx core.App, member *core.Record) error {
	if !isMember(member) || member.Id == "" {
		return ErrNotMember
	}
	for _, collection := range []string{store.Credentials, store.RecoveryCodes, store.ResetLinks} {
		if _, err := tx.DB().Delete(collection, dbx.HashExp{"member": member.Id}).Execute(); err != nil {
			return err
		}
	}
	member.Set("passkey_user_handle", "")
	return nil
}

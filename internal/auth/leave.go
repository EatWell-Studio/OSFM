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
// A member who left by themselves is named to maintainers only (M2-Q10: their main name stays for the member list and
// the invite tree): [LeftByThemselves] tells them apart from members a maintainer removed (D7), whose records look the
// same otherwise.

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

// LeftByThemselves returns which of members left the circle by themselves (an [AuditLeave] entry names them), by
// internal record ID. Members still in the circle, removed by a maintainer or never named are not in it.
func LeftByThemselves(app core.App, members []*core.Record) (map[string]bool, error) {
	byUUID := map[string]string{}
	for _, m := range members {
		if m != nil && !m.GetDateTime("left_at").IsZero() {
			byUUID[m.GetString(store.FieldUUID)] = m.Id
		}
	}
	out := map[string]bool{}
	if len(byUUID) == 0 {
		return out, nil
	}
	uuids := make([]any, 0, len(byUUID))
	for u := range byUUID {
		uuids = append(uuids, u)
	}
	var targets []string
	if err := app.DB().Select("target_uuid").Distinct(true).From(store.AuditLog).
		Where(dbx.HashExp{"action": AuditLeave, "target_type": store.Members}).
		AndWhere(dbx.In("target_uuid", uuids...)).Column(&targets); err != nil {
		return nil, err
	}
	for _, u := range targets {
		out[byUUID[u]] = true
	}
	return out, nil
}

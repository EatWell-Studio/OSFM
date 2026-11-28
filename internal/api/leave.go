package api

import (
	"database/sql"
	"net/http"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/auth"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/store"
)

// Leaving the circle (D9, E2, E6; M2-Q10), T038. POST [LeavePath] with a fresh proof (auth.RequireFresh) and within the
// write budget: the member leaves, choosing what happens to their recommendations. One transaction does all of it:
//
//   - [LeaveDelete]: every live recommendation of theirs — main name and pseudonym, shared, private, hidden, on places
//     that were deleted — is deleted as its author deletes it (store.DeleteRecommendation: content erased, soft-deleted,
//     revisions removed). Reports others made of them stay, as when the author deletes one.
//   - [LeaveKeep]: shared recommendations stay where they are. Main-name ones are signed as by a member who left
//     (domain.ResolveSignature: no name, authorLeft), pseudonym ones keep the pseudonym, so that nothing ties the two
//     together (M2-Q10). Private ones, which nobody but the author could ever see again, are deleted as above.
//   - Signing in: all credentials (passwords with their TOTP secrets, passkeys), recovery codes and reset links for
//     the member are deleted (auth.DeleteSignInData); members.left_at is set, and the members hook of internal/auth
//     ends every session of theirs and revokes their unused invites in the same transaction. The login name stays
//     taken (never reused), the main name stays for the maintainers' member list and invite tree, the pseudonym stays
//     for the recommendations that show it; the external links are cleared. Pending reset links a maintainer who
//     leaves made for other members are revoked (auth.RevokeResetLinksCreatedBy).
//   - What was theirs alone: their notices are deleted, and so are their open reports (a report a maintainer resolved
//     stays with the decision, never naming who made it). Their place in the invite tree stays, as for a removed
//     member (T035): who invited them, and whom they invited.
//   - Audit [auth.AuditLeave] with what they chose, nothing else.
//
// The last maintainer cannot leave (409 [CodeLastMaintainer]): the circle would have nobody to run it. The response
// ends the session on this device too (the cookie is cleared); the web app then forgets everything it fetched, as on
// signing out.

// LeavePath is the route of leaving the circle.
const LeavePath = "/api/osfm/me/leave"

// What happens to the recommendations of a member who leaves ([LeaveRequest].Recommendations).
const (
	// LeaveDelete deletes all of them.
	LeaveDelete = "delete"
	// LeaveKeep keeps the shared ones: main-name ones signed as by a member who left, pseudonym ones with the
	// pseudonym. Private ones are deleted.
	LeaveKeep = "keep"
)

// LeaveRequest is the body of POST [LeavePath].
type LeaveRequest struct {
	// Recommendations is LeaveDelete or LeaveKeep; required.
	Recommendations string `json:"recommendations"`
}

// LeftCircle is the response of POST [LeavePath].
type LeftCircle struct {
	// Recommendations is the choice made.
	Recommendations string `json:"recommendations"`
	// DeletedRecommendations is the number of the member's recommendations deleted: all of them with LeaveDelete,
	// the private ones with LeaveKeep.
	DeletedRecommendations int `json:"deletedRecommendations"`
}

// registerLeave registers the route of this feature.
func registerLeave(se *core.ServeEvent, s *server) {
	se.Router.POST(LeavePath, handleLeave).Bind(auth.RequireFresh(), s.WriteBudget())
}

func handleLeave(e *core.RequestEvent) error {
	var req LeaveRequest
	if err := readJSON(e, &req, DefaultMaxBody); err != nil {
		return requestError(e, err)
	}
	if req.Recommendations != LeaveDelete && req.Recommendations != LeaveKeep {
		return badRequest(e)
	}
	member := auth.CurrentMember(e)
	var deleted int
	err := e.App.RunInTransaction(func(tx core.App) error {
		m, err := tx.FindRecordById(store.Members, member.Id)
		if err != nil {
			return err
		}
		if !auth.CanSignIn(m) {
			return sql.ErrNoRows // left already, by a request a moment ago
		}
		deleted, err = leaveCircle(tx, m, req.Recommendations == LeaveDelete)
		return err
	})
	if err != nil {
		return answerConflict(e, err)
	}
	// The session row went with the others (the members hook); this clears the cookie as signing out does.
	if err := auth.SignOut(e); err != nil {
		return e.InternalServerError("", err)
	}
	return respond(e, http.StatusOK, LeftCircle{Recommendations: req.Recommendations, DeletedRecommendations: deleted})
}

// leaveCircle makes m, a member in the circle, leave it through tx, deleting all their recommendations when deleteAll
// is true and only the private ones otherwise. It returns the number of recommendations deleted.
func leaveCircle(tx core.App, m *core.Record, deleteAll bool) (int, error) {
	if auth.IsMaintainer(m) {
		n, err := countMaintainers(tx)
		if err != nil {
			return 0, err
		}
		if n <= 1 {
			return 0, &errConflict{CodeLastMaintainer}
		}
	}

	// Live records, not the visible ones: private, hidden and those on deleted places too.
	recs, err := store.Query(tx, store.Recommendations).Where(dbx.HashExp{store.Recommendations + ".author": m.Id}).All()
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, rec := range recs {
		if !deleteAll && rec.GetString("visibility") != domain.VisibilityPrivate {
			continue
		}
		if err := store.DeleteRecommendation(tx, rec); err != nil {
			return 0, err
		}
		deleted++
	}

	if _, err := tx.DB().Delete(store.Notices, dbx.HashExp{"member": m.Id}).Execute(); err != nil {
		return 0, err
	}
	if _, err := tx.DB().Delete(store.Reports, dbx.HashExp{"reporter": m.Id, "resolution": ""}).Execute(); err != nil {
		return 0, err
	}
	if err := auth.DeleteSignInData(tx, m); err != nil {
		return 0, err
	}
	// Reset links a maintainer made for others: the token they were shown must stop working.
	if err := auth.RevokeResetLinksCreatedBy(tx, m, m, auth.ResetLinkRevokeCreatorLeft); err != nil {
		return 0, err
	}
	m.Set("external_links", []any{})
	if err := markLeft(tx, m); err != nil {
		return 0, err
	}
	choice := LeaveKeep
	if deleteAll {
		choice = LeaveDelete
	}
	return deleted, store.WriteAudit(tx, m, auth.AuditLeave, store.Members, m.GetString(store.FieldUUID),
		map[string]any{"recommendations": choice})
}

package api_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/auth"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/store"
	"github.com/EatWell-Studio/OSFM/internal/testapp"
)

// saveRaw writes a made-up record of collection with values, through the store hooks.
func saveRaw(t *testing.T, a *testapp.App, collection string, values map[string]any) *core.Record {
	t.Helper()
	c, err := a.FindCachedCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(c)
	for k, v := range values {
		r.Set(k, v)
	}
	if err := a.Save(r); err != nil {
		t.Fatalf("%s: %v", collection, err)
	}
	return r
}

// signInData writes made-up sign-in records for member: a passkey, a recovery code and an unused reset link.
func signInData(t *testing.T, a *testapp.App, member *core.Record) {
	t.Helper()
	id := member.Id
	saveRaw(t, a, store.Credentials, map[string]any{"member": id, "kind": auth.CredentialPasskey,
		"credential_id": "test-credential-" + id, "public_key": "test-key"})
	saveRaw(t, a, store.RecoveryCodes, map[string]any{"member": id, "code_hash": "test-recovery-hash-" + id})
	saveRaw(t, a, store.ResetLinks, map[string]any{"member": id, "created_by": a.Maintainer.Id,
		"code_hash": "test-reset-hash-" + id, "expires_at": dbTime(time.Now().Add(day))})
	setMember(t, a, member, dbx.Params{"passkey_user_handle": "dGVzdC1oYW5kbGUtbWFkZS11cA"}) // #nosec G101 -- made up
}

// usedInvite writes a made-up invite of inviter that invitee used.
func usedInvite(t *testing.T, a *testapp.App, inviter, invitee *core.Record) {
	t.Helper()
	saveRaw(t, a, store.Invites, map[string]any{"code_hash": "test-invite-hash-" + invitee.Id, "created_by": inviter.Id,
		"used_by": invitee.Id, "used_at": dbTime(time.Now()), "expires_at": dbTime(time.Now().Add(day))})
}

func count(t *testing.T, a *testapp.App, collection string, where dbx.HashExp) int64 {
	t.Helper()
	n, err := a.CountRecords(collection, where)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// checkSignInGone checks that member left: no session can be made, and nothing to sign in with is left.
func checkSignInGone(t *testing.T, a *testapp.App, member *core.Record) {
	t.Helper()
	m := reload(t, a, member)
	if auth.CanSignIn(m) || m.GetDateTime("left_at").IsZero() {
		t.Error("the member who left can still sign in")
	}
	if _, _, err := auth.CreateSession(a, m); !errors.Is(err, auth.ErrCannotSignIn) {
		t.Errorf("a session for the member who left: %v", err)
	}
	for _, c := range []string{store.Credentials, store.RecoveryCodes, store.ResetLinks, store.Sessions,
		store.Notices} {
		if n := count(t, a, c, dbx.HashExp{"member": member.Id}); n != 0 {
			t.Errorf("%d %s rows left", n, c)
		}
	}
	if m.GetString("passkey_user_handle") != "" {
		t.Error("the passkey user handle is still there")
	}
	var links []any
	if err := m.UnmarshalJSONField("external_links", &links); err != nil || len(links) != 0 {
		t.Errorf("external links %v (%v)", links, err)
	}
}

// leaveAs leaves the circle with c, choosing recommendations.
func leaveAs(t *testing.T, c *testapp.Client, recommendations string) api.LeftCircle {
	t.Helper()
	r := c.Post(api.LeavePath, api.LeaveRequest{Recommendations: recommendations}).Expect(http.StatusOK)
	cookie := r.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "Max-Age=0") {
		t.Errorf("the session cookie is not cleared: %q", cookie)
	}
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q", r.Header().Get("Cache-Control"))
	}
	return testapp.Decode[api.LeftCircle](r)
}

// noneOf checks that none of secrets is in any of the responses.
func noneOf(t *testing.T, secrets []string, responses ...*testapp.Response) {
	t.Helper()
	for _, r := range responses {
		body := r.Body.String()
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Errorf("%s %s (%d) contains %q", r.Method, r.Path, r.Code, s)
			}
		}
	}
}

// TestLeaveRefused: leaving needs a session, a known choice and a fresh proof; a refused request changes nothing.
func TestLeaveRefused(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	keep := api.LeaveRequest{Recommendations: api.LeaveKeep}
	a.As(testapp.Anonymous).Post(api.LeavePath, keep).Expect(http.StatusUnauthorized)
	member := a.As(testapp.Member)
	for _, body := range []any{nil, map[string]any{}, api.LeaveRequest{Recommendations: "hide"},
		map[string]any{"recommendations": true}} {
		member.Post(api.LeavePath, body).Expect(http.StatusBadRequest)
	}
	stale := a.As(testapp.Author)
	makeStale(t, a, a.Author)
	if e := testapp.Decode[auth.AuthError](stale.Post(api.LeavePath, keep).Expect(http.StatusForbidden)); e.Code !=
		auth.CodeReauthRequired {
		t.Errorf("stale: %+v", e)
	}
	for _, m := range []*core.Record{a.Member, a.Author} {
		if !auth.CanSignIn(reload(t, a, m)) {
			t.Errorf("%s left", m.GetString("display_name"))
		}
	}
	if n := auditCount(t, a, auth.AuditLeave); n != 0 {
		t.Errorf("%d leave audit entries", n)
	}
}

// TestLeaveKeep: the author leaves keeping their recommendations. The main-name one is signed as by a member who left,
// the pseudonym one keeps the pseudonym, the private one is deleted; nothing anyone gets names the author (uuid, login
// name, main name, links), but the maintainers' member list and invite tree. Their sign-in data, notices and open
// reports are gone, their invites revoked; they cannot sign in.
func TestLeaveKeep(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	signInData(t, a, a.Author)
	setMember(t, a, a.Author, dbx.Params{"can_invite": true})
	author := a.As(testapp.Author)
	author.Post(auth.InvitesPath, auth.CreateInviteRequest{Days: 7}).Expect(http.StatusCreated)
	a.SeedNotice(a.Author, domain.NoticeRestored, uuidOf(a.Recommendation))
	// The author reports two of the member's recommendations; a maintainer resolves one of the reports.
	var reported []*core.Record
	for i, name := range []string{"Test Report Cafe", "Test Report Bar"} {
		place := a.SeedPlace(testapp.PlaceSeed{Name: name, Lat: 0.33 + float64(i)/1000, Lon: 7.05})
		rec := a.SeedRecommendation(testapp.RecommendationSeed{Place: place, Author: a.Member})
		report(author, rec, api.ReportReasonAdvertising, "Test note").Expect(http.StatusCreated)
		reported = append(reported, rec)
	}
	a.As(testapp.Maintainer).Post(recPath(api.ResolvePath, reported[1]),
		api.ResolveRequest{Resolution: api.ResolutionRestored}).Expect(http.StatusOK)
	// A member the author invited, and an edit with a revision on the kept recommendation.
	invitee := addMember(t, a, "Invitee", a.Author, auth.RoleMember)
	usedInvite(t, a, a.Author, invitee)
	edited := a.Recommendation.GetString("text") + " (edited)"
	in := api.RecommendationInput{Attitude: domain.AttitudeGood, Text: edited, Visibility: domain.VisibilityCircle}
	author.Post(recPath(api.RecommendationPath, a.Recommendation), in).Expect(http.StatusOK)

	left := leaveAs(t, author, api.LeaveKeep)
	if left.Recommendations != api.LeaveKeep || left.DeletedRecommendations != 1 {
		t.Errorf("left: %+v", left)
	}
	author.Get(auth.MePath).Expect(http.StatusUnauthorized)
	checkSignInGone(t, a, a.Author)
	m := reload(t, a, a.Author)
	if m.GetString("display_name") != "Test Author" || m.GetString("pseudonym") != "Test Pen Name" ||
		m.GetString("login_name") != "test_author" {
		t.Errorf("names kept: %q %q %q", m.GetString("display_name"), m.GetString("pseudonym"), m.GetString("login_name"))
	}
	invites, err := a.FindAllRecords(store.Invites, dbx.HashExp{"created_by": a.Author.Id, "used_by": ""})
	if err != nil || len(invites) != 1 || invites[0].GetDateTime("revoked_at").IsZero() {
		t.Errorf("the unused invite is not revoked (%v)", err)
	}
	if n := count(t, a, store.Reports, dbx.HashExp{"reporter": a.Author.Id}); n != 1 {
		t.Errorf("%d reports of the author left, want the resolved one", n)
	}
	if n := count(t, a, store.Reports, dbx.HashExp{"reporter": a.Author.Id, "resolution": ""}); n != 0 {
		t.Errorf("%d open reports of the author left", n)
	}
	private := reload(t, a, a.PrivateRecommendation)
	if !store.IsDeleted(private) || private.GetString("text") != "" {
		t.Errorf("the private recommendation: deleted %v, text %q", store.IsDeleted(private), private.GetString("text"))
	}
	for _, rec := range []*core.Record{a.Recommendation, a.PseudonymRecommendation} {
		if store.IsDeleted(reload(t, a, rec)) {
			t.Errorf("%s was deleted", uuidOf(rec))
		}
	}
	entry, err := a.FindFirstRecordByData(store.AuditLog, "action", auth.AuditLeave)
	if err != nil {
		t.Fatal(err)
	}
	var details map[string]any
	if err := entry.UnmarshalJSONField("details", &details); err != nil || len(details) != 1 ||
		details["recommendations"] != api.LeaveKeep || entry.GetString("actor") != a.Author.Id ||
		entry.GetString("target_uuid") != uuidOf(a.Author) {
		t.Errorf("audit entry: %v %v, actor %s", details, err, entry.GetString("actor"))
	}

	// What members and maintainers see.
	secrets := []string{uuidOf(a.Author), "test_author", "Test Author", testapp.AuthorLink}
	city := "?city=" + testapp.CitySlug
	var responses []*testapp.Response
	for _, id := range []testapp.Identity{testapp.Member, testapp.Maintainer} {
		c := a.As(id)
		main := testapp.Decode[api.PlaceCard](c.Get(recPath(api.PlaceCardPath, a.Place)).Expect(http.StatusOK))
		if len(main.Recommendations) != 1 || !main.Recommendations[0].AuthorLeft ||
			main.Recommendations[0].DisplayName != "" || main.Recommendations[0].IsMine ||
			len(main.Recommendations[0].ExternalLinks) != 0 || main.Counts.Good != 1 {
			t.Errorf("%s: the main-name recommendation: %+v", id, main)
		}
		pen := testapp.Decode[api.PlaceCard](c.Get(recPath(api.PlaceCardPath, a.PseudonymPlace)).Expect(http.StatusOK))
		if len(pen.Recommendations) != 1 || pen.Recommendations[0].AuthorLeft ||
			pen.Recommendations[0].DisplayName != "Test Pen Name" || pen.Counts.MustTry != 1 {
			t.Errorf("%s: the pseudonym recommendation: %+v", id, pen)
		}
		c.Get(recPath(api.PlaceCardPath, a.PrivatePlace)).Expect(http.StatusNotFound)
		for _, path := range []string{api.MapPlacesPath + city, api.SignaturesPath + city, api.ExportPlacesPath,
			api.ExportRecommendationsPath, api.PersonalExportPath, api.NoticesPath,
			recPath(api.RecommendationRevisionsPath, a.Recommendation), recPath(api.PlaceCardPath, a.Place),
			recPath(api.PlaceCardPath, a.PseudonymPlace)} {
			responses = append(responses, c.Get(path).Expect(http.StatusOK))
		}
	}
	// Members' own invite lists (the maintainers' list of all invites names everyone, as their member list does).
	responses = append(responses, a.As(testapp.Member).Get(auth.InvitesPath).Expect(http.StatusOK))
	maintainer := a.As(testapp.Maintainer)
	responses = append(responses, maintainer.Get(api.ReviewQueuePath).Expect(http.StatusOK))
	inviteeClient := a.SignedIn(invitee)
	responses = append(responses, inviteeClient.Get(api.PersonalExportPath).Expect(http.StatusOK))
	noneOf(t, secrets, responses...)
	noneOf(t, []string{"Test private text"}, responses...)
	if ex := testapp.Decode[api.PersonalExport](inviteeClient.Get(api.PersonalExportPath)); ex.Account.InvitedBy != "" {
		t.Errorf("the invitee's export names the inviter who left: %q", ex.Account.InvitedBy)
	}

	// The maintainers' member list and invite tree still have the main name (M2-Q10), never the pseudonym.
	for _, path := range []string{auth.MembersPath, api.MemberTreePath} {
		body := maintainer.Get(path).Expect(http.StatusOK).Body.String()
		if !strings.Contains(body, uuidOf(a.Author)) || !strings.Contains(body, "Test Author") ||
			strings.Contains(body, "Test Pen Name") || strings.Contains(body, "test_author") {
			t.Errorf("%s: %s", path, body)
		}
	}

	// A maintainer acting on the kept recommendation writes no notice for the member who left.
	maintainer.Post(recPath(api.HidePath, a.Recommendation), api.HideRequest{Reason: "Test reason"}).
		Expect(http.StatusOK)
	if n := count(t, a, store.Notices, dbx.HashExp{"member": a.Author.Id}); n != 0 {
		t.Errorf("%d notices for the member who left", n)
	}
	// Left already: no session, no second leave.
	a.As(testapp.Anonymous).Post(api.LeavePath, api.LeaveRequest{Recommendations: api.LeaveKeep}).
		Expect(http.StatusUnauthorized)
	a.CheckNoInternalIDs()
}

// TestLeaveDelete: a member leaves deleting their recommendations: every one of them (main name, pseudonym, private,
// hidden, on a deleted place) is erased and soft-deleted with its revisions; maps, cards, counts and both layer exports
// no longer have them. The member who invited them sees their invite as used by nobody named.
func TestLeaveDelete(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	writer := addMember(t, a, "Writer", a.Member, auth.RoleMember)
	setMember(t, a, writer, dbx.Params{"pseudonym": "Test Quill"})
	writer = reload(t, a, writer)
	usedInvite(t, a, a.Member, writer)
	signInData(t, a, writer)
	grandchild := addMember(t, a, "Grandchild", writer, auth.RoleMember)

	shared := a.SeedPlace(testapp.PlaceSeed{Name: "Test Shared Grill", Lat: 0.342, Lon: 7.062})
	other := a.SeedRecommendation(testapp.RecommendationSeed{Place: shared, Author: a.Member,
		Attitude: domain.AttitudeOK, Text: "Test other text"})
	seed := func(name string, s testapp.RecommendationSeed, deletedPlace bool) *core.Record {
		place := shared
		if name != "" {
			place = a.SeedPlace(testapp.PlaceSeed{Name: name, Lat: 0.336, Lon: 7.058, Deleted: deletedPlace})
		}
		s.Place, s.Author = place, writer
		return a.SeedRecommendation(s)
	}
	recs := []*core.Record{
		seed("", testapp.RecommendationSeed{Attitude: domain.AttitudeMustTry, Text: "Test writer main text",
			Dishes: []string{"Test dish"}, Season: "Test season", VisitedOn: "2026-01-02"}, false),
		seed("Test Quill Kitchen", testapp.RecommendationSeed{DisplayAs: domain.SignAsPseudonym,
			Text: "Test writer pen text"}, false),
		seed("Test Quiet Corner", testapp.RecommendationSeed{Visibility: domain.VisibilityPrivate,
			Text: "Test writer private text"}, false),
		seed("Test Hidden Hut", testapp.RecommendationSeed{HiddenKind: store.HiddenByMaintainer,
			HiddenReason: "Test reason", HiddenBy: a.Maintainer, Text: "Test writer hidden text"}, false),
		seed("Test Gone Diner", testapp.RecommendationSeed{Text: "Test writer gone text"}, true),
	}
	saveRaw(t, a, store.RecommendationRevisions, map[string]any{"recommendation": recs[0].Id, "editor_role": "author",
		"editor": writer.Id, "snapshot": map[string]any{"text": "Test writer old text"}})
	// Another member reports the main-name recommendation: the report stays, as when the author deletes it.
	report(a.As(testapp.Author), recs[0], api.ReportReasonOther, "Test note").Expect(http.StatusCreated)

	left := leaveAs(t, a.SignedIn(writer), api.LeaveDelete)
	if left.Recommendations != api.LeaveDelete || left.DeletedRecommendations != len(recs) {
		t.Errorf("left: %+v", left)
	}
	checkSignInGone(t, a, writer)
	for _, rec := range recs {
		r := reload(t, a, rec)
		if !store.IsDeleted(r) {
			t.Errorf("%s is not deleted", r.GetString("text"))
		}
		for _, f := range store.ErasedFields {
			if v := r.GetString(f); v != "" && v != "[]" {
				t.Errorf("%s: %s is %q", uuidOf(r), f, v)
			}
		}
	}
	if n := count(t, a, store.RecommendationRevisions, dbx.HashExp{"recommendation": recs[0].Id}); n != 0 {
		t.Errorf("%d revisions left", n)
	}
	if n := count(t, a, store.Reports, dbx.HashExp{"recommendation": recs[0].Id}); n != 1 {
		t.Errorf("%d reports of the deleted recommendation, want 1", n)
	}

	secrets := []string{uuidOf(writer), "test_writer", "Test Writer", "Test Quill", "Test writer"}
	for _, rec := range recs {
		secrets = append(secrets, uuidOf(rec))
	}
	city := "?city=" + testapp.CitySlug
	var responses []*testapp.Response
	for _, id := range []testapp.Identity{testapp.Member, testapp.Author, testapp.Maintainer} {
		c := a.As(id)
		card := testapp.Decode[api.PlaceCard](c.Get(recPath(api.PlaceCardPath, shared)).Expect(http.StatusOK))
		if len(card.Recommendations) != 1 || card.Recommendations[0].UUID != uuidOf(other) ||
			card.Counts != (api.PlaceCounts{OK: 1}) {
			t.Errorf("%s: the shared place: %+v", id, card)
		}
		paths := []string{api.MapPlacesPath + city, api.SignaturesPath + city, api.ExportPlacesPath,
			api.ExportRecommendationsPath, api.NoticesPath}
		if id != testapp.Maintainer {
			paths = append(paths, auth.InvitesPath) // the maintainers' list of all invites names everyone
		}
		if id != testapp.Author {
			paths = append(paths, api.PersonalExportPath) // the author's lists their own report, by recommendation uuid
		}
		for _, path := range paths {
			responses = append(responses, c.Get(path).Expect(http.StatusOK))
		}
	}
	responses = append(responses, a.As(testapp.Maintainer).Get(api.ReviewQueuePath).Expect(http.StatusOK),
		a.SignedIn(grandchild).Get(api.PersonalExportPath).Expect(http.StatusOK))
	noneOf(t, secrets, responses...)
	for _, name := range []string{"Test Quill Kitchen", "Test Quiet Corner", "Test Hidden Hut"} {
		noneOf(t, []string{name}, responses...)
	}

	// The member who invited the writer sees the invite as used, by nobody named; maintainers still see who.
	list := testapp.Decode[auth.InviteList](a.As(testapp.Member).Get(auth.InvitesPath).Expect(http.StatusOK))
	if len(list.Invites) != 1 || list.Invites[0].State != auth.InviteUsed || list.Invites[0].UsedBy != nil {
		t.Errorf("the inviter's list: %+v", list.Invites)
	}
	all := a.As(testapp.Maintainer).Get(auth.InvitesPath).Expect(http.StatusOK).Body.String()
	if !strings.Contains(all, uuidOf(writer)) {
		t.Error("the maintainers' invite list does not name the member who left")
	}
	a.CheckNoInternalIDs()
}

// TestRemovedNotNamed: a member removed by a maintainer (T035) is named to maintainers only, as one who left by
// themselves (M2-Q10): the member who invited them sees the invite as used by nobody named, and the members they
// invited no longer find their main name in their personal export.
func TestRemovedNotNamed(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	removed := addMember(t, a, "Removed", a.Member, auth.RoleMember)
	usedInvite(t, a, a.Member, removed)
	invitee := addMember(t, a, "Removed Invitee", removed, auth.RoleMember)
	if ex := testapp.Decode[api.PersonalExport](a.SignedIn(invitee).Get(api.PersonalExportPath).
		Expect(http.StatusOK)); ex.Account.InvitedBy != "Test Removed" {
		t.Fatalf("before the removal, the invitee's export names %q", ex.Account.InvitedBy)
	}
	a.As(testapp.Maintainer).Post(memberPath(api.MemberRemovePath, removed),
		api.RemoveMemberRequest{Recommendations: api.RecommendationsKeep, Reason: "Test reason"}).Expect(http.StatusOK)

	r := a.As(testapp.Member).Get(auth.InvitesPath).Expect(http.StatusOK)
	list := testapp.Decode[auth.InviteList](r)
	if len(list.Invites) != 1 || list.Invites[0].State != auth.InviteUsed || list.Invites[0].UsedBy != nil {
		t.Errorf("the inviter's list: %+v", list.Invites)
	}
	exported := a.SignedIn(invitee).Get(api.PersonalExportPath).Expect(http.StatusOK)
	if ex := testapp.Decode[api.PersonalExport](exported); ex.Account.InvitedBy != "" {
		t.Errorf("the invitee's export names the removed inviter: %q", ex.Account.InvitedBy)
	}
	noneOf(t, []string{uuidOf(removed), `"Test Removed"`}, r, exported)
	all := a.As(testapp.Maintainer).Get(auth.InvitesPath).Expect(http.StatusOK).Body.String()
	if !strings.Contains(all, uuidOf(removed)) || !strings.Contains(all, "Test Removed") {
		t.Error("the maintainers' invite list does not name the removed member")
	}
}

// TestLeaveLastMaintainer: the last maintainer cannot leave; with a second one, one of them can, and then the other is
// the last.
func TestLeaveLastMaintainer(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	keep := api.LeaveRequest{Recommendations: api.LeaveKeep}
	expectCode(t, a.As(testapp.Maintainer).Post(api.LeavePath, keep).Expect(http.StatusConflict), api.CodeLastMaintainer)
	if !auth.CanSignIn(reload(t, a, a.Maintainer)) {
		t.Fatal("the last maintainer left")
	}
	deputy := addMember(t, a, "Deputy", a.Maintainer, auth.RoleMaintainer)
	leaveAs(t, a.As(testapp.Maintainer), api.LeaveDelete)
	checkSignInGone(t, a, a.Maintainer)
	expectCode(t, a.SignedIn(deputy).Post(api.LeavePath, keep).Expect(http.StatusConflict), api.CodeLastMaintainer)
}

// resetLinkAs creates a reset link for member as the maintainer c, returning its token and uuid.
func resetLinkAs(t *testing.T, c *testapp.Client, member *core.Record) (string, string) {
	t.Helper()
	created := testapp.Decode[auth.CreatedResetLink](c.Post(auth.ResetLinksPath,
		auth.CreateResetLinkRequest{Member: uuidOf(member)}).Expect(http.StatusCreated))
	return created.Token, created.ResetLink.UUID
}

// checkResetLinkRevoked checks that token is refused like any invalid link, and that the maintainers' list (seen by
// c) shows the link as revoked.
func checkResetLinkRevoked(t *testing.T, a *testapp.App, c *testapp.Client, token, link string) {
	t.Helper()
	check := testapp.Decode[auth.ResetCheckResponse](a.Client().Post(auth.ResetCheckPath,
		auth.ResetTokenRequest{Token: token}).Expect(http.StatusOK))
	if check.Valid || check.LoginName != "" || check.DisplayName != "" {
		t.Errorf("the token still works: %+v", check)
	}
	list := testapp.Decode[auth.ResetLinkList](c.Get(auth.ResetLinksPath).Expect(http.StatusOK))
	for _, l := range list.ResetLinks {
		if l.UUID == link {
			if l.State != auth.ResetLinkRevoked || l.RevokedAt == nil {
				t.Errorf("the link: %+v", l)
			}
			return
		}
	}
	t.Errorf("the link %s is not listed", link)
}

// TestLeaveRevokesResetLinks: the reset links a maintainer made for other members stop working when the maintainer
// leaves the circle, or loses the role; links made by other maintainers are not touched.
func TestLeaveRevokesResetLinks(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	deputy := addMember(t, a, "Deputy", a.Maintainer, auth.RoleMaintainer)
	deputyClient := a.SignedIn(deputy)
	token, link := resetLinkAs(t, deputyClient, a.Member)
	otherToken, _ := resetLinkAs(t, a.As(testapp.Maintainer), a.Author)
	if !testapp.Decode[auth.ResetCheckResponse](a.Client().Post(auth.ResetCheckPath,
		auth.ResetTokenRequest{Token: token})).Valid {
		t.Fatal("the new link does not work")
	}
	leaveAs(t, deputyClient, api.LeaveKeep)
	checkResetLinkRevoked(t, a, a.As(testapp.Maintainer), token, link)
	if !testapp.Decode[auth.ResetCheckResponse](a.Client().Post(auth.ResetCheckPath,
		auth.ResetTokenRequest{Token: otherToken})).Valid {
		t.Error("another maintainer's link was revoked")
	}
	entry, err := a.FindFirstRecordByFilter(store.AuditLog, "action = {:a} && target_uuid = {:l}",
		map[string]any{"a": auth.AuditRevokeResetLink, "l": link})
	if err != nil {
		t.Fatal(err)
	}
	if entry.GetString("actor") != deputy.Id {
		t.Errorf("revoke audit actor %s", entry.GetString("actor"))
	}

	// Demotion: a second deputy makes a link, then the maintainer takes the role away.
	second := addMember(t, a, "Second Deputy", a.Maintainer, auth.RoleMaintainer)
	token, link = resetLinkAs(t, a.SignedIn(second), a.Member)
	a.As(testapp.Maintainer).Post(memberPath(api.MemberRolePath, second), api.RoleRequest{Role: api.RoleMember}).
		Expect(http.StatusOK)
	checkResetLinkRevoked(t, a, a.As(testapp.Maintainer), token, link)
	a.CheckNoInternalIDs()
}

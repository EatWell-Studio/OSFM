package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/auth"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/settings"
	"github.com/EatWell-Studio/OSFM/internal/store"
	"github.com/EatWell-Studio/OSFM/internal/testapp"
)

// TestIdentities calls the routes that exist so far as each of the four identities of the permission tests
// (docs/architecture.md §6), on the app as `osfm serve` boots it: what an anonymous caller, a member, an author and a
// maintainer may do. The author is a member like any other until the recommendation routes (M2) give authors rights
// over their own recommendations. No response contains an internal ID.
func TestIdentities(t *testing.T) {
	a := testapp.Start(t, testapp.Options{Bind: bind})
	const (
		anon       = testapp.Anonymous
		member     = testapp.Member
		author     = testapp.Author
		maintainer = testapp.Maintainer
	)
	// The roles as the members see them (first: the last case below makes the member and the author leave).
	for id, role := range map[testapp.Identity]string{member: auth.RoleMember, author: auth.RoleMember,
		maintainer: auth.RoleMaintainer} {
		if me := testapp.Decode[auth.Me](a.As(id).Get(auth.MePath).Expect(http.StatusOK)); me.Role != role {
			t.Errorf("%s: role %q, want %q", id, me.Role, role)
		}
	}
	for _, tc := range []struct {
		name string
		send func(c *testapp.Client) *testapp.Response
		want map[testapp.Identity]int
	}{
		{"who am I", func(c *testapp.Client) *testapp.Response { return c.Get(auth.MePath) },
			map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		{"the instance's name and cities", func(c *testapp.Client) *testapp.Response { return c.Get(api.InstancePath) },
			map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		{"changing the instance settings", func(c *testapp.Client) *testapp.Response {
			return c.Post(api.InstancePath, api.InstanceUpdate{})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"the city index of the tiles", func(c *testapp.Client) *testapp.Response { return c.Get("/tiles/") },
			map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		// Members see their own invites (T034); the seeded member and author have their invite permission off.
		{"the invite list", func(c *testapp.Client) *testapp.Response { return c.Get(auth.InvitesPath) },
			map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		{"creating an invite", func(c *testapp.Client) *testapp.Response {
			return c.Post(auth.InvitesPath, auth.CreateInviteRequest{Days: 1})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 201}},
		{"whether I may invite", func(c *testapp.Client) *testapp.Response { return c.Get(api.InviteStatusPath) },
			map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		{"switching a member's invite permission", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.InvitePermissionPath, "{uuid}", a.Member.GetString(store.FieldUUID), 1),
				api.InvitePermissionRequest{CanInvite: new(bool)})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"opening inviting early", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.InviteEarlyPath, "{uuid}", a.Member.GetString(store.FieldUUID), 1), nil)
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		// The invite tree, removal, branches and roles (T035): maintainers only; the requests change nothing.
		{"the invite tree", func(c *testapp.Client) *testapp.Response { return c.Get(api.MemberTreePath) },
			map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"removing oneself", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.MemberRemovePath, "{uuid}", a.Maintainer.GetString(store.FieldUUID), 1),
				api.RemoveMemberRequest{Recommendations: api.RecommendationsKeep, Reason: "Test reason"})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 409}},
		{"previewing a branch", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.BranchPreviewPath, "{uuid}", a.Member.GetString(store.FieldUUID), 1),
				api.BranchPreviewRequest{Action: api.BranchRemove})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"acting on a branch that is not what was previewed", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.BranchPath, "{uuid}", a.Member.GetString(store.FieldUUID), 1),
				api.BranchRequest{Action: api.BranchStopInvites, Affected: []string{}})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 409}},
		{"keeping a member's role", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.MemberRolePath, "{uuid}", a.Member.GetString(store.FieldUUID), 1),
				api.RoleRequest{Role: api.RoleMember})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		// Reports and their review (T036). The member's and the maintainer's reports stay under the threshold of 3.
		{"reporting the author's recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.ReportPath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1),
				api.ReportRequest{Reason: api.ReportReasonUnverifiedClaim})
		}, map[testapp.Identity]int{anon: 401, member: 201, author: 400, maintainer: 201}},
		{"hiding without a reason", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.HidePath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1),
				api.HideRequest{})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 400}},
		{"unhiding a recommendation that is shown", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.UnhidePath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1), nil)
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 409}},
		{"the review queue", func(c *testapp.Client) *testapp.Response { return c.Get(api.ReviewQueuePath) },
			map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"keeping a shown recommendation hidden", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.ResolvePath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1),
				api.ResolveRequest{Resolution: api.ResolutionKeptHidden})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 409}},
		{"revealing the author of a reported recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.RevealAuthorPath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1),
				nil)
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},

		// Editing, revisions and deleting (T031). Deleting gets a new recommendation or place for every call.
		{"editing the author's recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.RecommendationPath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1),
				api.RecommendationInput{Attitude: domain.AttitudeGood, Text: "Test edited text"})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 200, maintainer: 200}},
		{"editing the author's private recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.RecommendationPath, "{uuid}",
				a.PrivateRecommendation.GetString(store.FieldUUID), 1),
				api.RecommendationInput{Attitude: domain.AttitudeOK, Text: "Test edited private text"})
		}, map[testapp.Identity]int{anon: 401, member: 404, author: 200, maintainer: 404}},
		{"changing the visibility of the author's recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.RecommendationPath, "{uuid}", a.Recommendation.GetString(store.FieldUUID), 1),
				api.RecommendationInput{Attitude: domain.AttitudeGood, Text: "Test edited text",
					Visibility: domain.VisibilityCircle})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 200, maintainer: 403}},
		{"the revisions of the author's recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Get(strings.Replace(api.RecommendationRevisionsPath, "{uuid}",
				a.Recommendation.GetString(store.FieldUUID), 1))
		}, map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		{"the revisions of the author's private recommendation", func(c *testapp.Client) *testapp.Response {
			return c.Get(strings.Replace(api.RecommendationRevisionsPath, "{uuid}",
				a.PrivateRecommendation.GetString(store.FieldUUID), 1))
		}, map[testapp.Identity]int{anon: 401, member: 404, author: 200, maintainer: 404}},
		{"deleting a recommendation of the author", func(c *testapp.Client) *testapp.Response {
			place := a.SeedPlace(testapp.PlaceSeed{Name: "Test Short-lived Place"})
			rec := a.SeedRecommendation(testapp.RecommendationSeed{Place: place, Author: a.Author})
			return c.Post(strings.Replace(api.RecommendationDeletePath, "{uuid}", rec.GetString(store.FieldUUID), 1), nil)
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 200, maintainer: 403}},
		{"editing a place", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.PlaceEditPath, "{uuid}", a.Place.GetString(store.FieldUUID), 1),
				api.EditPlaceRequest{PositionNote: new(string)})
		}, map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		{"editing a place only the author sees", func(c *testapp.Client) *testapp.Response {
			return c.Post(strings.Replace(api.PlaceEditPath, "{uuid}", a.PrivatePlace.GetString(store.FieldUUID), 1),
				api.EditPlaceRequest{PositionNote: new(string)})
		}, map[testapp.Identity]int{anon: 401, member: 404, author: 200, maintainer: 404}},
		{"deleting a place", func(c *testapp.Client) *testapp.Response {
			place := a.SeedPlace(testapp.PlaceSeed{Name: "Test Short-lived Place"})
			a.SeedRecommendation(testapp.RecommendationSeed{Place: place, Author: a.Member})
			return c.Post(strings.Replace(api.PlaceDeletePath, "{uuid}", place.GetString(store.FieldUUID), 1),
				api.DeletePlaceRequest{Reason: "Test reason"})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"my personal data export", func(c *testapp.Client) *testapp.Response { return c.Get(api.PersonalExportPath) },
			map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 200}},
		// Backups (T042): maintainers only; creating needs a fresh proof, which a new session has.
		{"the backup list", func(c *testapp.Client) *testapp.Response { return c.Get(api.BackupsPath) },
			map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"creating a backup", func(c *testapp.Client) *testapp.Response { return c.Post(api.BackupsPath, nil) },
			map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 201}},
		{"the member list", func(c *testapp.Client) *testapp.Response { return c.Get(auth.MembersPath) },
			map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 200}},
		{"creating a reset link for the member", func(c *testapp.Client) *testapp.Response {
			return c.Post(auth.ResetLinksPath, auth.CreateResetLinkRequest{Member: a.Member.GetString(store.FieldUUID)})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 201}},
		{"completing the setup", func(c *testapp.Client) *testapp.Response {
			return c.Post(auth.SetupCompletePath, settings.Instance{})
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 404}},
		{"the setup status", func(c *testapp.Client) *testapp.Response { return c.Get(auth.SetupPath) },
			map[testapp.Identity]int{anon: 404, member: 404, author: 404, maintainer: 404}},
		{"signing out without the X-OSFM header", func(c *testapp.Client) *testapp.Response {
			r, _ := http.NewRequest(http.MethodPost, auth.LogoutPath, http.NoBody)
			return c.Send(r)
		}, map[testapp.Identity]int{anon: 401, member: 403, author: 403, maintainer: 403}},
		{"signing out", func(c *testapp.Client) *testapp.Response { return c.Post(auth.LogoutPath, nil) },
			map[testapp.Identity]int{anon: 401, member: 204, author: 204, maintainer: 204}},
		// Leaving the circle (T038): every member, with a fresh proof (a new session has one); the only maintainer may
		// not. The last case: the member and the author leave for good.
		{"leaving with an unknown choice", func(c *testapp.Client) *testapp.Response {
			return c.Post(api.LeavePath, api.LeaveRequest{Recommendations: "hide"})
		}, map[testapp.Identity]int{anon: 401, member: 400, author: 400, maintainer: 400}},
		{"leaving the circle", func(c *testapp.Client) *testapp.Response {
			return c.Post(api.LeavePath, api.LeaveRequest{Recommendations: api.LeaveKeep})
		}, map[testapp.Identity]int{anon: 401, member: 200, author: 200, maintainer: 409}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, id := range testapp.Identities {
				// A new session for every call: signing out ends only that one.
				if r := tc.send(a.As(id)); r.Code != tc.want[id] {
					t.Errorf("%s: status %d, want %d: %s", id, r.Code, tc.want[id], r.Body.String())
				}
			}
		})
	}

	if got := a.Recommendation.GetString("author"); got != a.Author.Id {
		t.Errorf("the seeded recommendation's author is %s, not the author identity", got)
	}
	a.CheckNoInternalIDs()
}

// TestMembersRegisterAndSignIn registers a member with password and TOTP and one with a passkey through the real
// routes, signs each out and in again, and checks that a session ended on the server is refused.
func TestMembersRegisterAndSignIn(t *testing.T) {
	a := testapp.Start(t, testapp.Options{Bind: bind})

	pw := a.RegisterPasswordTOTP("test_pw")
	pk := a.RegisterPasskey("test_pk")
	for _, m := range []struct {
		name   string
		codes  []string
		client *testapp.Client
		signIn func() *testapp.Client
	}{
		{"password and TOTP", pw.RecoveryCodes, pw.Client, pw.SignIn},
		{"passkey", pk.RecoveryCodes, pk.Client, pk.SignIn},
	} {
		t.Run(m.name, func(t *testing.T) {
			if len(m.codes) != auth.RecoveryCodeCount {
				t.Errorf("%d recovery codes", len(m.codes))
			}
			// Signed in since the registration; signing out ends the session and clears the cookie.
			me := testapp.Decode[auth.Me](m.client.Get(auth.MePath).Expect(http.StatusOK))
			if me.Role != auth.RoleMember {
				t.Errorf("role %q", me.Role)
			}
			m.client.Post(auth.LogoutPath, nil).Expect(http.StatusNoContent)
			if m.client.Session() != "" {
				t.Error("the session cookie is still set after signing out")
			}
			m.client.Get(auth.MePath).Expect(http.StatusUnauthorized)

			c := m.signIn()
			if got := testapp.Decode[auth.Me](c.Get(auth.MePath).Expect(http.StatusOK)); got.UUID != me.UUID {
				t.Errorf("signed in as %s, registered as %s", got.UUID, me.UUID)
			}
			// Ended elsewhere: the server forgets the session, the browser still sends the cookie.
			a.Client().WithSession(c.Session()).Post(auth.LogoutPath, nil).Expect(http.StatusNoContent)
			c.Get(auth.MePath).Expect(http.StatusUnauthorized)
		})
	}
	a.CheckNoInternalIDs()
}

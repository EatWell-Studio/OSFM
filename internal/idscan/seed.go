package idscan

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/store"
)

// PlaceUUID is the uuid of the seeded live place with the member's pseudonym recommendation, which the seeded member
// and maintainer may see (the place card's probes).
const PlaceUUID = "0190a1b2-0000-7000-8000-00000000e101"

// Seeded is the made-up data [Seed] writes.
type Seeded struct {
	// IDs holds the internal identifiers no response may contain: the PocketBase record ID of every seeded record
	// and the ID of every OSFM collection.
	IDs []string
	// Records holds the seeded records by collection name.
	Records map[string][]*core.Record
	// Superuser is a seeded superuser (its ID is in IDs too).
	Superuser *core.Record
	// Member and Maintainer are seeded members who may sign in, with role member and maintainer.
	Member, Maintainer *core.Record
}

// Made-up invites [Seed] writes, for the probes of the invite routes.
const (
	// InviteCode is the code of the seeded active invite.
	InviteCode = "dGVzdC1pbnZpdGUtY29kZS1ub3QtYS1yZWFsLW9uZSE" // #nosec G101 -- made up
	// ActiveInviteUUID, UsedInviteUUID and ExpiredInviteUUID are the uuids of seeded invites in those states.
	ActiveInviteUUID  = "0190a1b2-0000-7000-8000-00000000a001"
	UsedInviteUUID    = "0190a1b2-0000-7000-8000-00000000a002"
	ExpiredInviteUUID = "0190a1b2-0000-7000-8000-00000000a003"
)

// Made-up credentials and reset links [Seed] writes, for the probes of the credential and reset routes.
const (
	// MemberPasskeyUUID is the uuid of the seeded member's only passkey.
	MemberPasskeyUUID = "0190a1b2-0000-7000-8000-00000000c001"
	// RecoveryCode is an unused recovery code of the seeded member.
	RecoveryCode = "0000-0000-0000-0001" // #nosec G101 -- made up
	// ResetToken is the token of the seeded member's active reset link.
	ResetToken = "dGVzdC1yZXNldC10b2tlbi1ub3QtYS1yZWFsLW9uZSE" // #nosec G101 -- made up
	// ActiveResetLinkUUID, UsedResetLinkUUID and ExpiredResetLinkUUID are the uuids of seeded reset links.
	ActiveResetLinkUUID  = "0190a1b2-0000-7000-8000-00000000b001"
	UsedResetLinkUUID    = "0190a1b2-0000-7000-8000-00000000b002"
	ExpiredResetLinkUUID = "0190a1b2-0000-7000-8000-00000000b003"
	// ResetMemberUUID is the uuid of a seeded member that maintainers may create reset links for.
	ResetMemberUUID = "0190a1b2-0000-7000-8000-00000000d001"
	// MaintainerUUID is the uuid of the seeded maintainer, LeftMemberUUID of a seeded member who left the circle.
	MaintainerUUID = "0190a1b2-0000-7000-8000-00000000d002"
	LeftMemberUUID = "0190a1b2-0000-7000-8000-00000000d003"
	// RemovableMemberUUID is the uuid of a seeded member in the circle, invited by the maintainer, whom the probes of
	// the removal route remove (no other probe names them).
	RemovableMemberUUID = "0190a1b2-0000-7000-8000-00000000d004"
	// LeavingMemberUUID is the uuid of a seeded member in the circle, with a passkey, a recovery code, a notice and a
	// recommendation of a place of their own, whom the probes of leaving the circle make leave (no other probe names
	// them or their records).
	LeavingMemberUUID = "0190a1b2-0000-7000-8000-00000000d005"
)

// NoticeUUID is the uuid of the seeded member's unread notice, which the seeded maintainer may not mark read.
const NoticeUUID = "0190a1b2-0000-7000-8000-00000000f001"

// UnrecommendedPlaceUUID is the uuid of a seeded live place with a single circle recommendation, by neither the seeded
// member nor the seeded maintainer: both may add theirs (the probes of new recommendations).
const UnrecommendedPlaceUUID = "0190a1b2-0000-7000-8000-00000000e001"

// Uuids of seeded recommendations, for the probes of reports and their review: MemberRecommendationUUID is the seeded
// member's pseudonym recommendation (of PlaceUUID, with an open report by the maintainer), HiddenRecommendationUUID a
// recommendation of the same place a maintainer hid, BakeryRecommendationUUID the only recommendation of
// UnrecommendedPlaceUUID (shown, nobody reported it).
const (
	MemberRecommendationUUID = "0190a1b2-0000-7000-8000-00000000e201"
	HiddenRecommendationUUID = "0190a1b2-0000-7000-8000-00000000e202"
	BakeryRecommendationUUID = "0190a1b2-0000-7000-8000-00000000e203"
)

// Uuids of seeded records for the probes of editing and deleting (T031): PrivatePlaceUUID is a place with two private
// recommendations, MemberPrivateRecommendationUUID by the seeded member and MaintainerPrivateRecommendationUUID by the
// seeded maintainer, so that each may delete their own while the other gets 404 whatever the order;
// DoomedPlaceUUID is a place with a circle recommendation that the maintainer's probe deletes;
// MemberSecretRecommendationUUID is the seeded member's private recommendation of another place, which no probe
// deletes (the member edits it, the maintainer gets 404).
const (
	PrivatePlaceUUID                    = "0190a1b2-0000-7000-8000-00000000e301"
	MemberPrivateRecommendationUUID     = "0190a1b2-0000-7000-8000-00000000e302"
	MaintainerPrivateRecommendationUUID = "0190a1b2-0000-7000-8000-00000000e303"
	DoomedPlaceUUID                     = "0190a1b2-0000-7000-8000-00000000e304"
	MemberSecretRecommendationUUID      = "0190a1b2-0000-7000-8000-00000000e305"
)

// Seed writes made-up records into every OSFM collection of app, a bootstrapped app with the OSFM migrations
// applied, including soft-deleted ones, and returns their internal IDs. It fails the test if a collection that is
// not one of PocketBase's system collections is left without a record: a task that adds a collection adds its records
// here, so that the scan covers it.
func Seed(t testing.TB, app core.App) *Seeded {
	t.Helper()
	s := &Seeded{Records: map[string][]*core.Record{}}
	save := func(collection string, values map[string]any) *core.Record {
		t.Helper()
		c, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			t.Fatal(err)
		}
		r := core.NewRecord(c)
		for k, v := range values {
			r.Set(k, v)
		}
		if c.IsAuth() {
			r.SetRandomPassword()
		}
		if err := app.Save(r); err != nil {
			t.Fatalf("seed %s: %v", collection, err)
		}
		s.Records[collection] = append(s.Records[collection], r)
		s.IDs = append(s.IDs, r.Id)
		return r
	}
	deleted := func(r *core.Record) {
		t.Helper()
		if err := store.SoftDelete(app, r); err != nil {
			t.Fatal(err)
		}
	}

	maintainer := save(store.Members, map[string]any{store.FieldUUID: MaintainerUUID, "login_name": "test_maintainer",
		"display_name": "Test Maintainer", "role": "maintainer", "can_invite": true,
		"passkey_user_handle": "dGVzdC1tYWludGFpbmVyLWhhbmRsZS1ub3QtcmVhbCE"}) // #nosec G101 -- made up
	member := save(store.Members, map[string]any{"login_name": "test_member", "display_name": "Test Member", // #nosec G101 -- made up
		"pseudonym": "Test Alias", "role": "member", "invited_by": maintainer.Id,
		"passkey_user_handle": "dGVzdC11c2VyLWhhbmRsZS1ub3QtYS1yZWFsLW9uZSE"})
	reset := save(store.Members, map[string]any{store.FieldUUID: ResetMemberUUID, "login_name": "test_reset",
		"display_name": "Test Reset", "role": "member", "invited_by": maintainer.Id})
	save(store.Members, map[string]any{store.FieldUUID: LeftMemberUUID, "login_name": "test_gone_away",
		"display_name": "Test Gone Away", "role": "member", "invited_by": maintainer.Id, "left_at": "2026-01-03 00:00:00Z"})
	save(store.Members, map[string]any{store.FieldUUID: RemovableMemberUUID, "login_name": "test_removable",
		"display_name": "Test Removable", "role": "member", "invited_by": maintainer.Id})
	leaving := save(store.Members, map[string]any{store.FieldUUID: LeavingMemberUUID, "login_name": "test_leaving",
		"display_name": "Test Leaving", "pseudonym": "Test Wanderer", "role": "member", "invited_by": maintainer.Id,
		"external_links":      []map[string]any{{"url": "https://example.test/leaving"}},
		"passkey_user_handle": "dGVzdC1sZWF2aW5nLWhhbmRsZS1ub3QtcmVhbCE"}) // #nosec G101 -- made up
	left := save(store.Members, map[string]any{"login_name": "test_left", "display_name": "Test Left",
		"role": "member", "invited_by": maintainer.Id})
	deleted(left)
	s.Member, s.Maintainer = member, maintainer
	m := member.Id

	save(store.Credentials, map[string]any{store.FieldUUID: MemberPasskeyUUID, "member": m, "kind": "passkey",
		"credential_id": "dGVzdC1jcmVk", // #nosec G101 -- made up
		"public_key":    "dGVzdC1rZXk", "sign_count": 3, "aaguid": "00000000-0000-0000-0000-000000000000",
		"transports": []string{"internal"}, "user_verified": true, "attestation_format": "none",
		"device_name": "Test Phone", "last_used_at": "2026-01-01 00:00:00Z"})
	save(store.Credentials, map[string]any{"member": maintainer.Id, "kind": "passkey", // #nosec G101 -- made up
		"credential_id": "dGVzdC1jcmVkLW1haW50YWluZXI", "public_key": "dGVzdC1rZXk", "user_verified": true})
	save(store.Credentials, map[string]any{"member": leaving.Id, "kind": "passkey", // #nosec G101 -- made up
		"credential_id": "dGVzdC1jcmVkLWxlYXZpbmc", "public_key": "dGVzdC1rZXk", "user_verified": true})
	save(store.RecoveryCodes, map[string]any{"member": leaving.Id, "code_hash": "test-hash-recovery-leaving"})
	save(store.RecoveryCodes, map[string]any{"member": m, "code_hash": "test-hash-recovery"})
	recoveryHash := sha256.Sum256([]byte(strings.ReplaceAll(RecoveryCode, "-", "")))
	save(store.RecoveryCodes, map[string]any{"member": m, "code_hash": hex.EncodeToString(recoveryHash[:])})
	// Invites in every state, with fixed uuids for the probes: used (by the member), active (its code is
	// InviteCode), expired and revoked.
	save(store.Invites, map[string]any{store.FieldUUID: UsedInviteUUID, "code_hash": strings.Repeat("1a", 32),
		"created_by": maintainer.Id, "used_by": m, "used_at": "2026-01-02 00:00:00Z", "expires_at": "2026-01-08 00:00:00Z"})
	inviteHash := sha256.Sum256([]byte(InviteCode))
	save(store.Invites, map[string]any{store.FieldUUID: ActiveInviteUUID, "code_hash": hex.EncodeToString(inviteHash[:]),
		"created_by": maintainer.Id, "expires_at": "2099-01-01 00:00:00Z"})
	save(store.Invites, map[string]any{store.FieldUUID: ExpiredInviteUUID, "code_hash": strings.Repeat("1b", 32),
		"created_by": maintainer.Id, "expires_at": "2020-01-01 00:00:00Z"})
	save(store.Invites, map[string]any{"code_hash": strings.Repeat("1c", 32), "created_by": maintainer.Id,
		"expires_at": "2099-01-01 00:00:00Z", "revoked_at": "2026-01-02 00:00:00Z"})
	resetHash := sha256.Sum256([]byte(ResetToken))
	save(store.ResetLinks, map[string]any{store.FieldUUID: ActiveResetLinkUUID, "code_hash": hex.EncodeToString(resetHash[:]),
		"member": m, "created_by": maintainer.Id, "expires_at": "2099-01-01 00:00:00Z"})
	save(store.ResetLinks, map[string]any{store.FieldUUID: UsedResetLinkUUID, "code_hash": "test-hash-reset-used",
		"member": m, "created_by": maintainer.Id, "expires_at": "2026-01-02 00:00:00Z", "used_at": "2026-01-01 12:00:00Z"})
	save(store.ResetLinks, map[string]any{store.FieldUUID: ExpiredResetLinkUUID, "code_hash": "test-hash-reset-expired",
		"member": m, "created_by": maintainer.Id, "expires_at": "2020-01-01 00:00:00Z"})
	save(store.AuditLog, map[string]any{"actor": maintainer.Id, "action": "test.seed"})
	// Sessions as stored: a hash of a token nobody holds, one live and one expired. The scan's member and maintainer
	// identities sign in with sessions of their own.
	save(store.Sessions, map[string]any{"member": m, "token_hash": strings.Repeat("0a", 32),
		"expires_at": "2030-01-01 00:00:00Z", "last_seen_at": "2026-01-01 00:00:00Z"})
	save(store.Sessions, map[string]any{"member": maintainer.Id, "token_hash": strings.Repeat("0b", 32),
		"expires_at": "2020-01-01 00:00:00Z"})

	place := save(store.Places, map[string]any{store.FieldUUID: PlaceUUID, "name": "Test Noodle Bar", "lat": 31.23,
		"lon": 121.47, "precision": "exact", "category": "restaurant", "status": "open"})
	gone := save(store.Places, map[string]any{"name": "Test Closed Cafe", "lat": 31.24, "lon": 121.48,
		"precision": "approx", "category": "cafe", "status": "closed"})
	deleted(gone)
	rec := save(store.Recommendations, map[string]any{store.FieldUUID: MemberRecommendationUUID, "place": place.Id,
		"author": m, "display_as": "pseudonym",
		"attitude": "good", "visibility": "circle", "text": "Test text"})
	private := save(store.Recommendations, map[string]any{"place": place.Id, "author": maintainer.Id,
		"display_as": "main", "attitude": "ok", "visibility": "private", "text": "Test private text"})
	deleted(private)
	save(store.Recommendations, map[string]any{store.FieldUUID: HiddenRecommendationUUID, "place": place.Id,
		"author": reset.Id, "display_as": "main", "attitude": "avoid", "visibility": "circle", "text": "Test hidden text", "hidden": true,
		"hidden_kind": store.HiddenByMaintainer, "hidden_at": "2026-01-04 00:00:00Z", "hidden_by": maintainer.Id,
		"hidden_reason": "Test hidden reason"})
	save(store.RecommendationRevisions, map[string]any{"recommendation": rec.Id, "editor_role": "author",
		"editor": m, "snapshot": map[string]any{"text": "Test old text"}})
	// An open report and one a maintainer resolved.
	save(store.Reports, map[string]any{"recommendation": rec.Id, "reporter": maintainer.Id,
		"reason": store.ReasonAdvertising, "note": "Test report note"})
	save(store.Reports, map[string]any{"recommendation": rec.Id, "reporter": reset.Id, "reason": store.ReasonOther,
		"note": "Test other note", "resolved_at": "2026-01-05 00:00:00Z", "resolved_by": maintainer.Id,
		"resolution": store.ResolutionRestored})
	// The member's notices: an unread one about their recommendation, and one read already.
	save(store.Notices, map[string]any{store.FieldUUID: NoticeUUID, "member": m, "kind": "maintainer_edited",
		"ref": rec.GetString(store.FieldUUID)})
	save(store.Notices, map[string]any{"member": m, "kind": "test", "read_at": "2026-01-06 00:00:00Z"})

	// The leaving member's recommendation, of a place nobody else recommends, and a notice about it.
	leavingPlace := save(store.Places, map[string]any{"name": "Test Farewell Kitchen", "lat": 31.239, "lon": 121.479,
		"precision": "exact", "category": "restaurant"})
	farewell := save(store.Recommendations, map[string]any{"place": leavingPlace.Id, "author": leaving.Id,
		"display_as": "main", "attitude": "good", "visibility": "circle", "text": "Test farewell text"})
	save(store.Notices, map[string]any{"member": leaving.Id, "kind": "restored",
		"ref": farewell.GetString(store.FieldUUID)})

	unrecommended := save(store.Places, map[string]any{store.FieldUUID: UnrecommendedPlaceUUID,
		"name": "Test Corner Bakery", "lat": 31.235, "lon": 121.475, "precision": "exact", "category": "bakery"})
	save(store.Recommendations, map[string]any{store.FieldUUID: BakeryRecommendationUUID, "place": unrecommended.Id,
		"author": reset.Id, "display_as": "main", "attitude": "must_try", "visibility": "circle", "text": "Test bakery text"})

	privatePlace := save(store.Places, map[string]any{store.FieldUUID: PrivatePlaceUUID, "name": "Test Quiet Teahouse",
		"lat": 31.236, "lon": 121.476, "precision": "exact", "category": "cafe"})
	save(store.Recommendations, map[string]any{store.FieldUUID: MemberPrivateRecommendationUUID,
		"place": privatePlace.Id, "author": m, "display_as": "main", "attitude": "good", "visibility": "private",
		"text": "Test member private text"})
	save(store.Recommendations, map[string]any{store.FieldUUID: MaintainerPrivateRecommendationUUID,
		"place": privatePlace.Id, "author": maintainer.Id, "display_as": "main", "attitude": "ok",
		"visibility": "private", "text": "Test maintainer private text"})
	doomed := save(store.Places, map[string]any{store.FieldUUID: DoomedPlaceUUID, "name": "Test Doomed Diner",
		"lat": 31.237, "lon": 121.477, "precision": "exact", "category": "restaurant"})
	save(store.Recommendations, map[string]any{"place": doomed.Id, "author": reset.Id, "display_as": "main",
		"attitude": "ok", "visibility": "circle", "text": "Test doomed text"})

	secret := save(store.Places, map[string]any{"name": "Test Hidden Courtyard", "lat": 31.238, "lon": 121.478,
		"precision": "area"})
	save(store.Recommendations, map[string]any{store.FieldUUID: MemberSecretRecommendationUUID, "place": secret.Id,
		"author": m, "display_as": "pseudonym", "attitude": "must_try", "visibility": "private",
		"text": "Test secret text"})

	// The single settings row exists from the migration; give it a made-up name and city.
	settings, err := app.FindRecordById(store.InstanceSettings, store.SettingsID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Set("name", "Test Circle")
	settings.Set("cities", []map[string]any{{"slug": "testcity", "name": "Test City",
		"bbox": []float64{121.3, 31.1, 121.6, 31.4}, "center": []float64{121.47, 31.23}}})
	if err := app.Save(settings); err != nil {
		t.Fatal(err)
	}
	s.Records[store.InstanceSettings] = []*core.Record{settings}
	s.IDs = append(s.IDs, settings.Id)

	s.Superuser = save(core.CollectionNameSuperusers, map[string]any{"email": "superuser@example.test"})

	collections, err := app.FindAllCollections()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range collections {
		if c.System {
			continue
		}
		s.IDs = append(s.IDs, c.Id)
		if len(s.Records[c.Name]) == 0 {
			t.Errorf("idscan.Seed writes no record into collection %s: add made-up records for it", c.Name)
		}
	}
	return s
}

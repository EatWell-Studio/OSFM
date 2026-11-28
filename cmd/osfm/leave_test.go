package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/auth"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/idscan"
	"github.com/EatWell-Studio/OSFM/internal/store"
	"github.com/EatWell-Studio/OSFM/internal/testapp"
)

// TestLeaveCredentials: members registered through the real routes, one with password and TOTP, one with a passkey,
// leave the circle (T038). Afterwards their credential, recovery code and session rows are gone, and neither the
// password, the passkey nor a recovery code gets them in again.
func TestLeaveCredentials(t *testing.T) {
	a := testapp.Start(t, testapp.Options{Bind: bind})
	pw := a.RegisterPasswordTOTP("test_pw_leaver")
	pk := a.RegisterPasskey("test_pk_leaver")
	pwOther := pw.SignIn() // a second device

	for _, m := range []struct {
		record *core.Record
		client *testapp.Client
		choice string
	}{{pw.Record, pw.Client, api.LeaveKeep}, {pk.Record, pk.Client, api.LeaveDelete}} {
		for _, c := range []string{store.Credentials, store.RecoveryCodes, store.Sessions} {
			if n, err := a.CountRecords(c, dbx.HashExp{"member": m.record.Id}); err != nil || n == 0 {
				t.Fatalf("%s: no %s rows before leaving (%v)", m.record.GetString("login_name"), c, err)
			}
		}
		m.client.Post(api.LeavePath, api.LeaveRequest{Recommendations: m.choice}).Expect(http.StatusOK)
		for _, c := range []string{store.Credentials, store.RecoveryCodes, store.Sessions, store.ResetLinks} {
			if n, err := a.CountRecords(c, dbx.HashExp{"member": m.record.Id}); err != nil || n != 0 {
				t.Errorf("%s: %d %s rows after leaving (%v)", m.record.GetString("login_name"), n, c, err)
			}
		}
	}
	pwOther.Get(auth.MePath).Expect(http.StatusUnauthorized)

	// The password is refused, and so are the recovery codes, as for an unknown login name.
	if r := a.Client().Post(auth.SignInPasswordPath,
		auth.SignInPasswordRequest{LoginName: pw.LoginName, Password: testapp.Password}); r.Code == http.StatusOK {
		t.Errorf("password sign-in after leaving: %d", r.Code)
	}
	for _, m := range []struct {
		login string
		codes []string
	}{{pw.LoginName, pw.RecoveryCodes}, {pk.LoginName, pk.RecoveryCodes}} {
		if r := a.Client().Post(auth.RecoverPath, auth.RecoverRequest{LoginName: m.login, Code: m.codes[0]}); r.Code ==
			http.StatusOK {
			t.Errorf("%s: recovery after leaving: %d", m.login, r.Code)
		}
	}
	// The passkey no longer names anyone.
	c := a.Client()
	var options struct {
		Options json.RawMessage `json:"options"`
		State   string          `json:"state"`
	}
	if err := json.Unmarshal(c.Post(auth.PasskeySignInOptionsPath, nil).Expect(http.StatusOK).Body.Bytes(),
		&options); err != nil {
		t.Fatal(err)
	}
	assertion, err := pk.Authenticator.Get(options.Options)
	if err != nil {
		t.Fatal(err)
	}
	if r := c.Post(auth.PasskeySignInPath, auth.PasskeySignInRequest{State: options.State, Credential: assertion}); r.Code ==
		http.StatusNoContent || c.Session() != "" {
		t.Errorf("passkey sign-in after leaving: %d", r.Code)
	}
	// The login names stay taken: nobody registers with them again.
	if r := a.Client().Post(auth.RegisterPasswordStartPath, auth.RegisterPasswordStartRequest{Invite: a.Invite(),
		LoginName: pw.LoginName, DisplayName: "Test Newcomer", Password: testapp.Password}); r.Code == http.StatusOK {
		t.Errorf("registering with the login name of a member who left: %d", r.Code)
	}
}

// TestLeaveNoTrace: a member with a main-name, a pseudonym and a private recommendation leaves keeping them; then
// every GET probe of the internal ID scan, sent as another member, has no trace of them (uuid, login name, main name,
// external link, private text), and neither has anything the maintainer gets, except the member list and the invite
// tree, which keep the main name (M2-Q10). The pseudonym recommendation still shows the pseudonym.
func TestLeaveNoTrace(t *testing.T) {
	app, seeded, _, osfmRoutes, h := bootForScan(t)
	leaving, err := store.FindByUUID(app, store.Members, idscan.LeavingMemberUUID)
	if err != nil {
		t.Fatal(err)
	}
	// The leaving member signs a recommendation of the place the probes look at with their pseudonym, and keeps a
	// private one; the seeded one of their own place is signed with the main name.
	place, err := store.FindByUUID(app, store.Places, idscan.PlaceUUID)
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range []map[string]any{
		{"place": place.Id, "display_as": domain.SignAsPseudonym, "visibility": domain.VisibilityCircle,
			"text": "Test wanderer text"},
		{"place": seeded.Records[store.Places][len(seeded.Records[store.Places])-1].Id, "display_as": domain.SignAsMain,
			"visibility": domain.VisibilityPrivate, "text": "Test leaving private text"},
	} {
		c, err := app.FindCachedCollectionByNameOrId(store.Recommendations)
		if err != nil {
			t.Fatal(err)
		}
		r := core.NewRecord(c)
		r.Load(values)
		r.Set("author", leaving.Id)
		r.Set("attitude", domain.AttitudeGood)
		if err := app.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	as := func(r idscan.Request, member *core.Record) idscan.Request {
		header, _ := sessionHeader(t, app, member)
		r.Header = r.Header.Clone()
		if r.Header == nil {
			r.Header = http.Header{}
		}
		for k, v := range header {
			r.Header[k] = v
		}
		return r
	}
	idscan.Scan(t, h, []idscan.Request{as(idscan.Request{Method: http.MethodPost, Path: api.LeavePath,
		Header: csrfHeader, Body: `{"recommendations":"keep"}`, Status: http.StatusOK}, leaving)}, nil)

	secrets := []string{idscan.LeavingMemberUUID, "test_leaving", "Test Leaving", "example.test/leaving",
		"Test leaving private text"}
	maintainerMayName := map[string]bool{"GET " + auth.MembersPath: true, "GET " + api.MemberTreePath: true}
	var reqs []idscan.Request
	for _, route := range osfmRoutes {
		if route.Method != http.MethodGet {
			continue
		}
		for _, p := range osfmProbes[route.String()] {
			p.Status = 0 // members and maintainers get different ones; only the contents matter here
			reqs = append(reqs, as(p, seeded.Member))
			if !maintainerMayName[route.String()] {
				reqs = append(reqs, as(p, seeded.Maintainer))
			}
		}
	}
	n := idscan.Scan(t, h, reqs, secrets)
	t.Logf("%d responses checked", n)

	// The pseudonym recommendation is still there, with the pseudonym.
	r := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, strings.Replace(api.PlaceCardPath, "{uuid}", idscan.PlaceUUID, 1), nil)
	req.RemoteAddr = idscan.ClientAddr()
	req.Header = as(idscan.Request{}, seeded.Member).Header
	h.ServeHTTP(r, req)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Test Wanderer") {
		t.Errorf("the place card: %d %s", r.Code, r.Body.String())
	}
}

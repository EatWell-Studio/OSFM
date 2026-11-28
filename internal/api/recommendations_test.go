package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/store"
	"github.com/EatWell-Studio/OSFM/internal/testapp"
)

// edit is a made-up edit of a recommendation.
func edit(text string) api.RecommendationInput {
	return api.RecommendationInput{Attitude: domain.AttitudeMustTry, Text: text, Dishes: []string{"Test dish"},
		TimeSlots: []string{"dinner"}, Season: "Test season", VisitedOn: "2026-02-01",
		Sources: []api.Source{{URL: "https://example.test/edit", Kind: "chat", Excerpt: "Test excerpt"}}}
}

func revisionsOf(t *testing.T, a *testapp.App, rec *core.Record) []*core.Record {
	t.Helper()
	revs, err := a.FindAllRecords(store.RecommendationRevisions, dbx.HashExp{"recommendation": rec.Id})
	if err != nil {
		t.Fatal(err)
	}
	return revs
}

// TestEditRecommendation: the author and maintainers edit, other members may not; every edit that changes the content
// leaves a revision with the content before it and the editor's role; a maintainer's edit marks the recommendation,
// notifies the author and is audited; maintainers cannot change the visibility, nobody the signature kind.
func TestEditRecommendation(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	path := recPath(api.RecommendationPath, a.Recommendation)

	a.As(testapp.Anonymous).Post(path, edit("Test anonymous")).Expect(http.StatusUnauthorized)
	expectError(t, a.As(testapp.Member).Post(path, edit("Test member")), http.StatusForbidden, api.CodeForbidden)
	if got := revisionsOf(t, a, a.Recommendation); len(got) != 0 {
		t.Fatalf("%d revisions after refused edits", len(got))
	}

	// The author: a revision with the content before the edit, no mark, no notice, no audit.
	view := testapp.Decode[api.RecommendationView](a.As(testapp.Author).Post(path, edit("Test edited by author")).
		Expect(http.StatusOK))
	if view.Text != "Test edited by author" || view.Attitude != domain.AttitudeMustTry || view.VisitedOn != "2026-02-01" ||
		!view.IsMine || view.EditedByMaintainerAt != nil || view.DisplayAs != domain.SignAsMain {
		t.Errorf("author's edit: %+v", view)
	}
	revs := revisionsOf(t, a, a.Recommendation)
	if len(revs) != 1 || revs[0].GetString("editor_role") != api.EditorRoleAuthor ||
		revs[0].GetString("editor") != a.Author.Id {
		t.Fatalf("revisions after the author's edit: %v", revs)
	}
	if s := store.ReadSnapshot(revs[0]); s.Text != "Test recommendation text" || s.Attitude != domain.AttitudeGood {
		t.Errorf("snapshot %+v", s)
	}
	if n := noticeKinds(t, a, a.Author, a.Recommendation); len(n) != 0 {
		t.Errorf("notices after the author's edit: %v", n)
	}

	// The same content again changes nothing and writes nothing.
	a.As(testapp.Author).Post(path, edit("Test edited by author")).Expect(http.StatusOK)
	if got := revisionsOf(t, a, a.Recommendation); len(got) != 1 {
		t.Errorf("%d revisions after an edit without changes", len(got))
	}

	// A maintainer: the visibility is the author's (403, nothing changes); then a content edit.
	withVisibility := edit("Test maintainer visibility")
	withVisibility.Visibility = domain.VisibilityCircle
	expectError(t, a.As(testapp.Maintainer).Post(path, withVisibility), http.StatusForbidden, api.CodeForbidden)
	r := a.As(testapp.Maintainer).Post(path, edit("Test edited by maintainer")).Expect(http.StatusOK)
	if strings.Contains(r.Body.String(), `"displayAs"`) || strings.Contains(r.Body.String(), `"visibility"`) {
		t.Errorf("the maintainer's view carries the signature kind or visibility: %s", r.Body.String())
	}
	view = testapp.Decode[api.RecommendationView](r)
	if view.Text != "Test edited by maintainer" || view.IsMine || view.EditedByMaintainerAt == nil {
		t.Errorf("maintainer's edit: %+v", view)
	}
	revs = revisionsOf(t, a, a.Recommendation)
	if len(revs) != 2 {
		t.Fatalf("%d revisions", len(revs))
	}
	roles := []string{revs[0].GetString("editor_role"), revs[1].GetString("editor_role")}
	slices.Sort(roles)
	if !slices.Equal(roles, []string{api.EditorRoleAuthor, api.EditorRoleMaintainer}) {
		t.Errorf("roles %v", roles)
	}
	if n := noticeKinds(t, a, a.Author, a.Recommendation); !slices.Equal(n, []string{domain.NoticeMaintainerEdited}) {
		t.Errorf("notices %v", n)
	}
	entries := audits(t, a, api.AuditRecommendationEdit, uuidOf(a.Recommendation))
	if len(entries) != 1 || entries[0].GetString("actor") != a.Maintainer.Id ||
		!strings.Contains(entries[0].GetString("details"), "text") {
		t.Errorf("audit %v", entries)
	}
	// The author sees the mark on the card.
	if v := recOnCard(t, a, a.As(testapp.Author), a.Recommendation); v == nil || v.EditedByMaintainerAt == nil {
		t.Errorf("author's card: %+v", v)
	}

	// Nobody changes the signature kind, whatever the value.
	for _, id := range []testapp.Identity{testapp.Author, testapp.Maintainer} {
		for _, as := range domain.Signatures {
			body := edit("Test signature")
			body.DisplayAs = as
			if e := expectError(t, a.As(id).Post(path, body), http.StatusBadRequest, api.CodeInvalidRequest); e.Data["field"] != "displayAs" {
				t.Errorf("%s %s: %+v", id, as, e)
			}
		}
	}
	// The rules of a new recommendation apply.
	if e := expectError(t, a.As(testapp.Author).Post(path, edit(" ")), http.StatusBadRequest, api.CodeInvalidRequest); e.Data["field"] != "text" {
		t.Errorf("empty text: %+v", e)
	}
	if got := reload(t, a, a.Recommendation); got.GetString("display_as") != domain.SignAsMain ||
		got.GetString("text") != "Test edited by maintainer" {
		t.Errorf("after refused edits: %v", got)
	}
	a.As(testapp.Author).Post(recPath(api.RecommendationPath, a.Place), edit("Test")).Expect(http.StatusNotFound)
	a.As(testapp.Author).Post("/api/osfm/recommendations/x", edit("Test")).Expect(http.StatusNotFound)
	a.CheckNoInternalIDs()
}

// TestEditPrivateAndHidden: a private recommendation is its author's alone (404 for maintainers too); the author
// changes its visibility without a revision; a hidden recommendation stays hidden when its author edits it.
func TestEditPrivateAndHidden(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	private := recPath(api.RecommendationPath, a.PrivateRecommendation)
	for _, id := range []testapp.Identity{testapp.Member, testapp.Maintainer} {
		expectError(t, a.As(id).Post(private, edit("Test")), http.StatusNotFound, api.CodeNotFound)
	}
	body := api.RecommendationInput{Attitude: domain.AttitudeOK, Text: "Test private text",
		Visibility: domain.VisibilityCircle}
	view := testapp.Decode[api.RecommendationView](a.As(testapp.Author).Post(private, body).Expect(http.StatusOK))
	if view.Visibility != domain.VisibilityCircle {
		t.Errorf("visibility %q", view.Visibility)
	}
	if got := revisionsOf(t, a, a.PrivateRecommendation); len(got) != 0 {
		t.Errorf("%d revisions after a visibility change", len(got))
	}
	if _, ok := cardOf(t, a.As(testapp.Member), a.PrivatePlace); !ok {
		t.Error("the place of a recommendation made circle-visible is not there for members")
	}
	body.Visibility = domain.VisibilityFederated
	expectError(t, a.As(testapp.Author).Post(private, body), http.StatusBadRequest, api.CodeInvalidRequest)

	place := a.SeedPlace(testapp.PlaceSeed{Name: "Test Hidden Place"})
	hidden := a.SeedRecommendation(testapp.RecommendationSeed{Place: place, Author: a.Author,
		HiddenKind: store.HiddenByMaintainer, HiddenReason: "Test reason", HiddenBy: a.Maintainer})
	path := recPath(api.RecommendationPath, hidden)
	a.As(testapp.Member).Post(path, edit("Test")).Expect(http.StatusNotFound)
	view = testapp.Decode[api.RecommendationView](a.As(testapp.Author).Post(path, edit("Test edited hidden")).
		Expect(http.StatusOK))
	if view.Hidden == nil || view.Hidden.Kind != store.HiddenByMaintainer || view.Hidden.Reason != "Test reason" {
		t.Errorf("hidden after the author's edit: %+v", view.Hidden)
	}
	if !store.IsHidden(reload(t, a, hidden)) {
		t.Error("not hidden after the author's edit")
	}
	view = testapp.Decode[api.RecommendationView](a.As(testapp.Maintainer).Post(path, edit("Test edited hidden 2")).
		Expect(http.StatusOK))
	if view.Hidden == nil {
		t.Error("not hidden after the maintainer's edit")
	}
}

// TestRevisions: everybody who may see a recommendation reads its revisions, newest first, with the role and the
// content only.
func TestRevisions(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	path := recPath(api.RecommendationPath, a.PseudonymRecommendation)
	a.As(testapp.Author).Post(path, edit("Test first edit")).Expect(http.StatusOK)
	a.As(testapp.Maintainer).Post(path, edit("Test second edit")).Expect(http.StatusOK)
	a.As(testapp.Author).Post(path, edit("Test third edit")).Expect(http.StatusOK)

	revisions := recPath(api.RecommendationRevisionsPath, a.PseudonymRecommendation)
	a.As(testapp.Anonymous).Get(revisions).Expect(http.StatusUnauthorized)
	for _, id := range []testapp.Identity{testapp.Member, testapp.Author, testapp.Maintainer} {
		r := a.As(id).Get(revisions).Expect(http.StatusOK)
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", id, r.Header().Get("Cache-Control"))
		}
		body := r.Body.String()
		for _, leak := range []string{uuidOf(a.Author), uuidOf(a.Maintainer), "Test Author", "Test Maintainer",
			"Test Pen Name", `"displayAs"`, `"visibility"`, `"editor"`, "pseudonym"} {
			if strings.Contains(body, leak) {
				t.Errorf("%s: the revisions contain %q: %s", id, leak, body)
			}
		}
		got := testapp.Decode[api.RecommendationRevisions](r).Revisions
		if len(got) != 3 {
			t.Fatalf("%s: %d revisions", id, len(got))
		}
		wantRoles := []string{api.EditorRoleAuthor, api.EditorRoleMaintainer, api.EditorRoleAuthor}
		wantTexts := []string{"Test second edit", "Test first edit", "Test pen name text"}
		for i, rev := range got {
			if rev.EditorRole != wantRoles[i] || rev.Content.Text != wantTexts[i] || !store.IsUUID(rev.UUID) {
				t.Errorf("%s: revision %d: %+v", id, i, rev)
			}
		}
		if c := got[0].Content; c.VisitedOn != "2026-02-01" || len(c.Sources) != 1 || c.Sources[0].Kind != "chat" {
			t.Errorf("%s: content %+v", id, c)
		}
	}
	// None for a recommendation never edited; 404 for one the caller may not see.
	if got := testapp.Decode[api.RecommendationRevisions](a.As(testapp.Member).
		Get(recPath(api.RecommendationRevisionsPath, a.Recommendation)).Expect(http.StatusOK)); len(got.Revisions) != 0 {
		t.Errorf("revisions of an unedited recommendation: %+v", got)
	}
	private := recPath(api.RecommendationRevisionsPath, a.PrivateRecommendation)
	for _, id := range []testapp.Identity{testapp.Member, testapp.Maintainer} {
		expectError(t, a.As(id).Get(private), http.StatusNotFound, api.CodeNotFound)
	}
	a.As(testapp.Author).Get(private).Expect(http.StatusOK)
	a.CheckNoInternalIDs()
}

// TestDeleteRecommendation: only the author deletes; the tombstone has no content, the revisions are gone, and the
// recommendation is on no card and in no count.
func TestDeleteRecommendation(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	other := a.SeedRecommendation(testapp.RecommendationSeed{Place: a.Place, Author: a.Member, Text: "Test other"})
	edited := recPath(api.RecommendationPath, a.Recommendation)
	a.As(testapp.Author).Post(edited, edit("Test before deleting")).Expect(http.StatusOK)
	a.As(testapp.Maintainer).Post(edited, edit("Test before deleting 2")).Expect(http.StatusOK)

	path := recPath(api.RecommendationDeletePath, a.Recommendation)
	a.As(testapp.Anonymous).Post(path, nil).Expect(http.StatusUnauthorized)
	for _, id := range []testapp.Identity{testapp.Member, testapp.Maintainer} {
		expectError(t, a.As(id).Post(path, nil), http.StatusForbidden, api.CodeForbidden)
	}
	got := testapp.Decode[api.DeletedRecommendation](a.As(testapp.Author).Post(path, nil).Expect(http.StatusOK))
	if got.Recommendation != uuidOf(a.Recommendation) {
		t.Errorf("response %+v", got)
	}
	tomb := reload(t, a, a.Recommendation)
	if !store.IsDeleted(tomb) {
		t.Fatal("not deleted")
	}
	for _, f := range store.ErasedFields {
		if v := tomb.GetString(f); v != "" && v != "[]" && v != "null" {
			t.Errorf("tombstone %s = %q", f, v)
		}
	}
	if n := len(revisionsOf(t, a, a.Recommendation)); n != 0 {
		t.Errorf("%d revisions left", n)
	}
	for _, id := range []testapp.Identity{testapp.Member, testapp.Author, testapp.Maintainer} {
		card, ok := cardOf(t, a.As(id), a.Place)
		if !ok {
			t.Fatalf("%s: the place with another recommendation is gone", id)
		}
		if len(card.Recommendations) != 1 || card.Recommendations[0].UUID != uuidOf(other) ||
			card.Counts != (api.PlaceCounts{Good: 1}) {
			t.Errorf("%s: card %+v", id, card)
		}
	}
	// Deleted is gone: deleting again, editing and the revisions are 404.
	a.As(testapp.Author).Post(path, nil).Expect(http.StatusNotFound)
	a.As(testapp.Author).Post(edited, edit("Test")).Expect(http.StatusNotFound)
	a.As(testapp.Author).Get(recPath(api.RecommendationRevisionsPath, a.Recommendation)).Expect(http.StatusNotFound)
	// The author may recommend the place again (M2-Q1 counts live recommendations only).
	a.As(testapp.Author).Post(recommendationsPath(uuidOf(a.Place)),
		api.RecommendationInput{Attitude: domain.AttitudeOK, Text: "Test again"}).Expect(http.StatusCreated)

	// A place whose only recommendation is deleted stays, but nobody sees it.
	only := recPath(api.RecommendationDeletePath, a.PseudonymRecommendation)
	a.As(testapp.Author).Post(only, nil).Expect(http.StatusOK)
	for _, id := range []testapp.Identity{testapp.Member, testapp.Author, testapp.Maintainer} {
		if _, ok := cardOf(t, a.As(id), a.PseudonymPlace); ok {
			t.Errorf("%s: the place without recommendations is visible", id)
		}
	}
	if p := reload(t, a, a.PseudonymPlace); store.IsDeleted(p) {
		t.Error("the place was deleted with its last recommendation")
	}
	a.CheckNoInternalIDs()
}

// TestEditPlace: members who see a place change its fields; changes are audited and the place keeps no member field;
// new coordinates must be inside a city and replace the source coordinates; landmarks must be visible places and
// must not form a cycle.
func TestEditPlace(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	path := recPath(api.PlaceEditPath, a.Place)

	a.As(testapp.Anonymous).Post(path, api.EditPlaceRequest{Name: ptr("Test Anonymous")}).Expect(http.StatusUnauthorized)
	card := testapp.Decode[api.PlaceCard](a.As(testapp.Member).Post(path, api.EditPlaceRequest{
		Name: ptr(" Test Dumpling Hall "), Aliases: &[]string{"Test Alias", "Test Alias", " "},
		Cuisine: &[]string{"noodle", "dumpling"}, PositionNote: ptr("Test corner"),
		Landmark: &api.LandmarkInput{Type: "text", Text: "Test landmark"}}).Expect(http.StatusOK))
	if card.Name != "Test Dumpling Hall" || !slices.Equal(card.Aliases, []string{"Test Alias"}) ||
		!slices.Equal(card.Cuisine, []string{"dumpling", "noodle"}) || card.PositionNote != "Test corner" ||
		card.Landmark == nil || card.Landmark.Text != "Test landmark" || card.Category != "restaurant" {
		t.Errorf("card %+v", card)
	}
	entries := audits(t, a, api.AuditPlaceEdit, uuidOf(a.Place))
	if len(entries) != 1 || entries[0].GetString("actor") != a.Member.Id {
		t.Fatalf("audit %v", entries)
	}
	var details struct{ Fields []string }
	if err := json.Unmarshal([]byte(entries[0].GetString("details")), &details); err != nil {
		t.Fatal(err)
	}
	if want := []string{api.PlaceFieldName, api.PlaceFieldAliases, api.PlaceFieldPositionNote, api.PlaceFieldLandmark,
		api.PlaceFieldCuisine}; !slices.Equal(details.Fields, want) {
		t.Errorf("audited fields %v, want %v", details.Fields, want)
	}
	// The place keeps no member field, and the card names no member.
	place := reload(t, a, a.Place)
	for _, f := range place.Collection().Fields {
		if strings.Contains(f.GetName(), "member") || strings.Contains(f.GetName(), "author") ||
			strings.Contains(f.GetName(), "editor") {
			t.Errorf("places has a member field %s", f.GetName())
		}
	}

	// Without changes: nothing is written.
	a.As(testapp.Author).Post(path, api.EditPlaceRequest{Name: ptr("Test Dumpling Hall"),
		Lat: ptr(place.GetFloat("lat")), Lon: ptr(place.GetFloat("lon"))}).Expect(http.StatusOK)
	if n := len(audits(t, a, api.AuditPlaceEdit, uuidOf(a.Place))); n != 1 {
		t.Errorf("%d audit entries after an edit without changes", n)
	}

	// Coordinates: inside a city, stored rounded, the source coordinates as sent.
	a.As(testapp.Author).Post(path, api.EditPlaceRequest{Lat: ptr(0.3412345), Lon: ptr(7.0612345),
		SourceCoord: &api.SourceCoordInput{Source: "search"}}).Expect(http.StatusOK)
	place = reload(t, a, a.Place)
	var source map[string]any
	_ = place.UnmarshalJSONField("source_coord", &source)
	if place.GetFloat("lat") != 0.34123 || place.GetFloat("lon") != 7.06123 || source["lat"] != 0.3412345 ||
		source["lon"] != 7.0612345 || source["source"] != "search" || source["crs"] != "wgs84" {
		t.Errorf("coordinates %v %v, source %v", place.GetFloat("lat"), place.GetFloat("lon"), source)
	}
	expectError(t, a.As(testapp.Author).Post(path, api.EditPlaceRequest{Lat: ptr(48.1), Lon: ptr(11.5)}),
		http.StatusBadRequest, api.CodeOutsideCities)
	if e := expectError(t, a.As(testapp.Author).Post(path, api.EditPlaceRequest{Lat: ptr(0.34)}),
		http.StatusBadRequest, api.CodeInvalidRequest); e.Data["field"] != "lon" {
		t.Errorf("lat alone: %+v", e)
	}
	for _, bad := range []api.EditPlaceRequest{{Name: ptr(" ")}, {Category: ptr("pharmacy")},
		{Precision: ptr("roughly")}, {Cuisine: &[]string{"martian"}}, {Landmark: &api.LandmarkInput{Type: "tree"}}} {
		expectError(t, a.As(testapp.Author).Post(path, bad), http.StatusBadRequest, api.CodeInvalidRequest)
	}

	// Landmarks: a visible place; not the place itself; no cycle; a place only the author sees is not one for others.
	toPseudonym := api.EditPlaceRequest{Landmark: &api.LandmarkInput{Type: "place", Place: uuidOf(a.PseudonymPlace)}}
	card = testapp.Decode[api.PlaceCard](a.As(testapp.Member).Post(path, toPseudonym).Expect(http.StatusOK))
	if card.Landmark == nil || card.Landmark.Place == nil || card.Landmark.Place.UUID != uuidOf(a.PseudonymPlace) {
		t.Errorf("landmark %+v", card.Landmark)
	}
	back := api.EditPlaceRequest{Landmark: &api.LandmarkInput{Type: "place", Place: uuidOf(a.Place)}}
	expectError(t, a.As(testapp.Member).Post(recPath(api.PlaceEditPath, a.PseudonymPlace), back),
		http.StatusBadRequest, api.CodeLandmarkCycle)
	expectError(t, a.As(testapp.Member).Post(path, back), http.StatusBadRequest, api.CodeLandmarkCycle)
	third := a.SeedPlace(testapp.PlaceSeed{Name: "Test Third Place"})
	a.SeedRecommendation(testapp.RecommendationSeed{Place: third, Author: a.Member})
	a.As(testapp.Member).Post(recPath(api.PlaceEditPath, a.PseudonymPlace),
		api.EditPlaceRequest{Landmark: &api.LandmarkInput{Type: "place", Place: uuidOf(third)}}).Expect(http.StatusOK)
	expectError(t, a.As(testapp.Member).Post(recPath(api.PlaceEditPath, third), back), http.StatusBadRequest,
		api.CodeLandmarkCycle)
	if e := expectError(t, a.As(testapp.Member).Post(path,
		api.EditPlaceRequest{Landmark: &api.LandmarkInput{Type: "place", Place: uuidOf(a.PrivatePlace)}}),
		http.StatusBadRequest, api.CodeInvalidRequest); e.Data["field"] != "landmark.place" {
		t.Errorf("invisible landmark: %+v", e)
	}
	// Removing the landmark.
	card = testapp.Decode[api.PlaceCard](a.As(testapp.Member).Post(path,
		api.EditPlaceRequest{Landmark: &api.LandmarkInput{Type: api.LandmarkNone}}).Expect(http.StatusOK))
	if card.Landmark != nil {
		t.Errorf("landmark after removing it: %+v", card.Landmark)
	}

	// A place only its author sees.
	expectError(t, a.As(testapp.Member).Post(recPath(api.PlaceEditPath, a.PrivatePlace),
		api.EditPlaceRequest{Name: ptr("Test")}), http.StatusNotFound, api.CodeNotFound)
	expectError(t, a.As(testapp.Maintainer).Post(recPath(api.PlaceEditPath, a.PrivatePlace),
		api.EditPlaceRequest{Name: ptr("Test")}), http.StatusNotFound, api.CodeNotFound)
	a.As(testapp.Author).Post(recPath(api.PlaceEditPath, a.PrivatePlace),
		api.EditPlaceRequest{Name: ptr("Test Secret Patisserie")}).Expect(http.StatusOK)
	a.CheckNoInternalIDs()
}

// TestEditPlaceKeepsHiddenLandmark: a landmark the editor may not see is kept when the edit does not touch it.
func TestEditPlaceKeepsHiddenLandmark(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	place := a.SeedPlace(testapp.PlaceSeed{Name: "Test Landmarked"})
	a.SeedRecommendation(testapp.RecommendationSeed{Place: place, Author: a.Member})
	place.Set("landmark", map[string]any{"type": "place", "place_uuid": uuidOf(a.PrivatePlace)})
	if err := a.Save(place); err != nil {
		t.Fatal(err)
	}
	card := testapp.Decode[api.PlaceCard](a.As(testapp.Member).Post(recPath(api.PlaceEditPath, place),
		api.EditPlaceRequest{Name: ptr("Test Landmarked Again")}).Expect(http.StatusOK))
	if card.Landmark != nil {
		t.Errorf("the member sees a landmark they may not: %+v", card.Landmark)
	}
	if !strings.Contains(reload(t, a, place).GetString("landmark"), uuidOf(a.PrivatePlace)) {
		t.Error("the landmark was dropped")
	}
}

// TestDeletePlace: only maintainers delete a place, with a reason; it is audited and the place is gone for everybody.
func TestDeletePlace(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	path := recPath(api.PlaceDeletePath, a.Place)
	a.As(testapp.Anonymous).Post(path, api.DeletePlaceRequest{Reason: "Test"}).Expect(http.StatusUnauthorized)
	for _, id := range []testapp.Identity{testapp.Member, testapp.Author} {
		expectError(t, a.As(id).Post(path, api.DeletePlaceRequest{Reason: "Test"}), http.StatusForbidden,
			api.CodeForbidden)
	}
	for _, reason := range []string{"", " ", strings.Repeat("x", api.MaxPlaceDeleteReasonLength+1)} {
		expectError(t, a.As(testapp.Maintainer).Post(path, api.DeletePlaceRequest{Reason: reason}),
			http.StatusBadRequest, api.CodeInvalidRequest)
	}
	expectError(t, a.As(testapp.Maintainer).Post(recPath(api.PlaceDeletePath, a.PrivatePlace),
		api.DeletePlaceRequest{Reason: "Test"}), http.StatusNotFound, api.CodeNotFound)
	got := testapp.Decode[api.DeletedPlace](a.As(testapp.Maintainer).Post(path,
		api.DeletePlaceRequest{Reason: "Test duplicate"}).Expect(http.StatusOK))
	if got.Place != uuidOf(a.Place) {
		t.Errorf("response %+v", got)
	}
	entries := audits(t, a, api.AuditPlaceDelete, uuidOf(a.Place))
	if len(entries) != 1 || entries[0].GetString("actor") != a.Maintainer.Id ||
		!strings.Contains(entries[0].GetString("details"), "Test duplicate") {
		t.Errorf("audit %v", entries)
	}
	if !store.IsDeleted(reload(t, a, a.Place)) {
		t.Error("not deleted")
	}
	for _, id := range []testapp.Identity{testapp.Member, testapp.Author, testapp.Maintainer} {
		if _, ok := cardOf(t, a.As(id), a.Place); ok {
			t.Errorf("%s: the deleted place is visible", id)
		}
		a.As(id).Get(recPath(api.RecommendationRevisionsPath, a.Recommendation)).Expect(http.StatusNotFound)
	}
	a.As(testapp.Maintainer).Post(path, api.DeletePlaceRequest{Reason: "Test"}).Expect(http.StatusNotFound)
}

// TestSignatureKindOnlyForAuthor: the signature kind (displayAs) is in the projection of the caller's own
// recommendations only; for every identity, nobody else's recommendation on a card, in an edit's response or in the
// review queue carries it (E2, M2-Q7).
func TestSignatureKindOnlyForAuthor(t *testing.T) {
	t.Parallel()
	a := start(t, api.DefaultLimits())
	// Recommendations by others at the author's places, one of them hidden (in the review queue).
	a.SeedRecommendation(testapp.RecommendationSeed{Place: a.PseudonymPlace, Author: a.Member,
		DisplayAs: domain.SignAsMain})
	a.SeedRecommendation(testapp.RecommendationSeed{Place: a.Place, Author: a.Maintainer,
		HiddenKind: store.HiddenByMaintainer, HiddenReason: "Test", HiddenBy: a.Maintainer})
	authors := map[testapp.Identity]*core.Record{testapp.Member: a.Member, testapp.Author: a.Author,
		testapp.Maintainer: a.Maintainer}

	type rawView struct {
		UUID      string  `json:"uuid"`
		IsMine    bool    `json:"isMine"`
		DisplayAs *string `json:"displayAs"`
	}
	check := func(id testapp.Identity, where string, views []rawView) {
		t.Helper()
		for _, v := range views {
			rec := findByUUID(t, a, store.Recommendations, v.UUID)
			mine := rec.GetString("author") == authors[id].Id
			switch {
			case mine != v.IsMine:
				t.Errorf("%s %s: %s isMine %v", id, where, v.UUID, v.IsMine)
			case mine && (v.DisplayAs == nil || *v.DisplayAs != rec.GetString("display_as")):
				t.Errorf("%s %s: own %s displayAs %v", id, where, v.UUID, v.DisplayAs)
			case !mine && v.DisplayAs != nil:
				t.Errorf("%s %s: someone else's %s carries displayAs %q", id, where, v.UUID, *v.DisplayAs)
			}
		}
	}
	for _, id := range testapp.Identities {
		c := a.As(id)
		for _, place := range []*core.Record{a.Place, a.PseudonymPlace, a.PrivatePlace} {
			r := c.Get(recPath(api.PlaceCardPath, place))
			if id == testapp.Anonymous {
				r.Expect(http.StatusUnauthorized)
				continue
			}
			if r.Code == http.StatusNotFound {
				continue
			}
			check(id, "card", testapp.Decode[struct {
				Recommendations []rawView `json:"recommendations"`
			}](r.Expect(http.StatusOK)).Recommendations)
		}
	}
	// The maintainer's edit of the author's pseudonym recommendation, and the review queue.
	r := a.As(testapp.Maintainer).Post(recPath(api.RecommendationPath, a.PseudonymRecommendation), edit("Test edit")).
		Expect(http.StatusOK)
	check(testapp.Maintainer, "edit", []rawView{testapp.Decode[rawView](r)})
	queue := testapp.Decode[struct {
		Items []struct {
			Recommendation rawView `json:"recommendation"`
		} `json:"items"`
	}](a.As(testapp.Maintainer).Get(api.ReviewQueuePath).Expect(http.StatusOK))
	if len(queue.Items) == 0 {
		t.Fatal("empty review queue")
	}
	for _, item := range queue.Items {
		check(testapp.Maintainer, "queue", []rawView{item.Recommendation})
	}
}

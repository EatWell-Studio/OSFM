package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/auth"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/idscan"
	"github.com/EatWell-Studio/OSFM/internal/store"
)

// The privacy review (T044): one member, here called Jia, with a main name, a pseudonym and external links, and
// recommendations of every kind that matters to the privacy invariants — signed with the main name, signed with the
// pseudonym, private, hidden by reports, edited by a maintainer. Every GET route of the instance is then called as
// another member, as Jia, as a maintainer and signed out, with the probes of the internal ID scan (the same route
// enumeration: a route without probes fails that scan) and the same requests for Jia's own places and
// recommendations; the exports are downloaded as part of it. TestPrivacyReview checks the invariants on every
// response, recounts every place's numbers and filters from what each caller can see, and checks the request and
// application logs of the whole run.

// Made-up data of the review: Jia, three members who report Jia, and Jia's places and recommendations.
const (
	jiaUUID     = "0190a1b2-0000-7000-8000-00000000d440"
	jiaLogin    = "test_jia_login"
	jiaMain     = "Test Jia Main"
	jiaAlias    = "Test Jia Alias"
	jiaLink     = "https://example.test/jia-link"
	jiaLinkName = "Test Jia Blog"

	jiaSearchTerm = "Test Jia Secret Search"
)

// jiaPlace is a place Jia creates, with the coordinates as entered (more than five decimals; the server keeps five).
type jiaPlace struct {
	key, name string
	lat, lon  float64
	// rounded are the coordinates as stored, as text: what must not reach a log either.
	rounded [2]string
}

var jiaPlaces = []jiaPlace{
	{key: "main", name: "Test Lantern Dumplings", lat: 31.1357911, lon: 121.3579111,
		rounded: [2]string{"31.13579", "121.35791"}},
	{key: "alias", name: "Test Willow Grill", lat: 31.1468122, lon: 121.3681222,
		rounded: [2]string{"31.14681", "121.36812"}},
	{key: "private", name: "Test Secret Orchard", lat: 31.1579233, lon: 121.3792333,
		rounded: [2]string{"31.15792", "121.37923"}},
	{key: "reported", name: "Test Rumour Kitchen", lat: 31.1681344, lon: 121.3813444,
		rounded: [2]string{"31.16813", "121.38134"}},
	{key: "edited", name: "Test Edited Bistro", lat: 31.1792411, lon: 121.3924411,
		rounded: [2]string{"31.17924", "121.39244"}},
}

// jiaRecommendations are Jia's first recommendation of each place, by the place's key.
var jiaRecommendations = map[string]api.RecommendationInput{
	"main": {Attitude: domain.AttitudeMustTry, Text: "Test jia main-name text", Dishes: []string{"Test jia main dish"},
		TimeSlots: []string{"lunch"}, Season: "Test jia main season", DisplayAs: domain.SignAsMain,
		Sources: []api.Source{{URL: "https://example.test/jia-main", Kind: "visited", Excerpt: "Test jia main excerpt"}}},
	"alias": {Attitude: domain.AttitudeGood, Text: "Test jia alias text", TimeSlots: []string{"dinner"},
		DisplayAs: domain.SignAsPseudonym},
	"private": {Attitude: domain.AttitudeGood, Text: "Test jia private text", Dishes: []string{"Test jia private dish"},
		Season: "Test jia private season", TimeSlots: []string{"breakfast"}, DisplayAs: domain.SignAsMain,
		Visibility: domain.VisibilityPrivate, Sources: []api.Source{{URL: "https://example.test/jia-private",
			Kind: "note", Excerpt: "Test jia private excerpt"}}},
	"reported": {Attitude: domain.AttitudeAvoid, Text: "Test jia reported text", TimeSlots: []string{"late_night"},
		DisplayAs: domain.SignAsPseudonym},
	"edited": {Attitude: domain.AttitudeOK, Text: "Test jia edited text", TimeSlots: []string{"afternoon"},
		DisplayAs: domain.SignAsMain},
}

// Texts written by later edits and reports, which no log may hold either.
const (
	jiaAliasRevisedText  = "Test jia alias text, revised"
	maintainerEditedText = "Test jia maintainer-edited text"
	reportNote           = "Test jia report note"
)

// privacyCaller is one identity of the review; member is nil for the signed-out caller.
type privacyCaller struct {
	name   string
	member *core.Record
}

// privacyReview is the instance of the review and what was created on it.
type privacyReview struct {
	t      *testing.T
	app    core.App
	h      http.Handler
	seeded *idscan.Seeded

	jia, reset *core.Record
	reporters  []*core.Record
	places     map[string]string // place key → uuid
	recs       map[string]string // place key → uuid of Jia's recommendation
	// apiRequests counts the requests sent to /api/osfm/, each of which the request log records.
	apiRequests int
	// responses counts the responses checked.
	responses int
}

// TestPrivacyReview is the cross-feature privacy check of T044 (PRD E1, E2, E3, C4, §8.2; the privacy invariants of
// architecture §3.4 and §3.9). See the comment at the top of this file.
func TestPrivacyReview(t *testing.T) {
	appLog := captureDefaultLog(t)
	app, seeded, _, osfmRoutes, h := bootForScan(t)
	r := &privacyReview{t: t, app: app, h: h, seeded: seeded, places: map[string]string{}, recs: map[string]string{}}
	r.setUp()

	callers := []privacyCaller{
		{name: "anonymous"},
		{name: "member", member: seeded.Member},
		{name: "author", member: r.jia},
		{name: "maintainer", member: seeded.Maintainer},
	}

	// Every GET route, with the internal ID scan's probes and the same requests for Jia's places and
	// recommendations.
	type getRequest struct{ route, path string }
	var reqs []getRequest
	seen := map[string]bool{}
	add := func(route, path string) {
		if !seen[path] {
			seen[path] = true
			reqs = append(reqs, getRequest{route, path})
		}
	}
	routes := 0
	for _, route := range osfmRoutes {
		if route.Method != http.MethodGet {
			continue
		}
		routes++
		probes := osfmProbes[route.String()]
		if len(probes) == 0 {
			t.Errorf("GET route %s has no probes (see TestNoInternalIDsInResponses)", route)
		}
		for _, p := range probes {
			add(route.String(), p.Path)
		}
		if strings.Contains(route.Path, "{uuid}") {
			for _, key := range sortedKeys(r.places) {
				add(route.String(), memberPath(route.Path, r.places[key]))
				add(route.String(), memberPath(route.Path, r.recs[key]))
			}
		}
	}
	for _, p := range jiaPlaces {
		add("GET "+api.PlacesNearbyPath, api.PlacesNearbyPath+"?"+url.Values{"lat": {fmt.Sprint(p.lat)},
			"lon": {fmt.Sprint(p.lon)}, "name": {p.name}}.Encode())
	}
	for _, name := range []string{jiaMain, jiaAlias} {
		add("GET "+api.MapPlacesPath, cityMapPath(url.Values{api.MapParamBy: {name}}))
	}

	exports := []string{api.ExportPlacesPath, api.ExportPlacesPath + "?city=testcity", api.ExportRecommendationsPath,
		api.ExportRecommendationsPath + "?city=testcity", api.PersonalExportPath}
	for _, path := range exports {
		if !seen[path] {
			t.Errorf("the probes no longer download %s", path)
		}
	}
	for _, c := range callers {
		for _, req := range reqs {
			res := r.get(c, req.path)
			if c.member != nil && slices.Contains(exports, req.path) && res.Code != http.StatusOK {
				t.Errorf("%s: %s: %d, want the export", c.name, req.path, res.Code)
			}
			r.check(c, req.route, req.path, res)
		}
	}
	t.Logf("%d GET routes, %d requests per caller", routes, len(reqs))

	// The numbers, the filters and the signatures, recomputed from what each caller sees.
	for _, c := range callers[1:] {
		r.recount(c)
	}
	r.checkSignatureFilter()

	r.checkLogs(appLog)
	t.Logf("%d responses checked, %d requests to /api/osfm/", r.responses, r.apiRequests)
}

// setUp creates Jia and the other members of the review, and Jia's places and recommendations through the routes.
func (r *privacyReview) setUp() {
	t, app := r.t, r.app
	members, err := app.FindCachedCollectionByNameOrId(store.Members)
	if err != nil {
		t.Fatal(err)
	}
	newMember := func(values map[string]any) *core.Record {
		m := core.NewRecord(members)
		m.Load(values)
		m.Set("role", auth.RoleMember)
		m.Set("invited_by", r.seeded.Maintainer.Id)
		m.SetRandomPassword()
		if err := app.Save(m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	r.jia = newMember(map[string]any{store.FieldUUID: jiaUUID, "login_name": jiaLogin, "display_name": jiaMain})
	for i := range 3 {
		r.reporters = append(r.reporters, newMember(map[string]any{
			store.FieldUUID: fmt.Sprintf("0190a1b2-0000-7000-8000-00000000d44%d", i+1),
			"login_name":    fmt.Sprintf("test_jia_reporter_%d", i+1), "display_name": fmt.Sprintf("Test Reporter %d", i+1)}))
	}
	// The maintainer's invite Jia joined with: the maintainer's invite list names Jia.
	invites, err := app.FindCachedCollectionByNameOrId(store.Invites)
	if err != nil {
		t.Fatal(err)
	}
	inv := core.NewRecord(invites)
	inv.Load(map[string]any{"code_hash": strings.Repeat("4a", 32), "created_by": r.seeded.Maintainer.Id,
		"used_by": r.jia.Id, "used_at": "2026-02-01 00:00:00Z", "expires_at": "2026-02-08 00:00:00Z"})
	if err := app.Save(inv); err != nil {
		t.Fatal(err)
	}
	if r.reset, err = store.FindByUUID(app, store.Members, idscan.ResetMemberUUID); err != nil {
		t.Fatal(err)
	}

	// Jia's pseudonym and external link, as Jia sets them.
	pseudonym, links := jiaAlias, []api.ExternalLink{{URL: jiaLink, Label: jiaLinkName}}
	r.post(r.jia, api.ProfilePath, api.ProfileUpdate{Pseudonym: &pseudonym, ExternalLinks: &links}, http.StatusOK)

	for _, p := range jiaPlaces {
		rec := jiaRecommendations[p.key]
		lat, lon := p.lat, p.lon
		var created api.CreatedPlace
		decode(t, r.post(r.jia, api.PlacesPath, api.CreatePlaceRequest{Name: p.name, Lat: &lat, Lon: &lon,
			Category: "restaurant", Recommendation: &rec}, http.StatusCreated), &created)
		r.places[p.key], r.recs[p.key] = created.Place, created.Recommendation
	}
	// Someone else recommends the place of the reported recommendation, so that the place stays on the map with a
	// count, without the hidden one.
	r.post(r.reset, memberPath(api.PlaceRecommendationsPath, r.places["reported"]), api.RecommendationInput{
		Attitude: domain.AttitudeGood, Text: "Test reset member's text", TimeSlots: []string{"lunch"}},
		http.StatusCreated)
	// Three members report it: hidden by reports at the default threshold.
	for _, reporter := range r.reporters {
		r.post(reporter, memberPath(api.ReportPath, r.recs["reported"]),
			api.ReportRequest{Reason: store.ReasonOther, Note: reportNote}, http.StatusCreated)
	}
	if rec, err := store.FindByUUID(app, store.Recommendations, r.recs["reported"]); err != nil ||
		rec.GetString("hidden_kind") != store.HiddenByReports {
		t.Fatalf("the reported recommendation is not hidden by reports (%v)", err)
	}
	// Jia revises the pseudonym recommendation; a maintainer edits another one.
	r.post(r.jia, memberPath(api.RecommendationPath, r.recs["alias"]), api.RecommendationInput{
		Attitude: domain.AttitudeGood, Text: jiaAliasRevisedText, TimeSlots: []string{"dinner"}}, http.StatusOK)
	r.post(r.seeded.Maintainer, memberPath(api.RecommendationPath, r.recs["edited"]), api.RecommendationInput{
		Attitude: domain.AttitudeOK, Text: maintainerEditedText, TimeSlots: []string{"afternoon"}}, http.StatusOK)
	// A place search: the term travels in the query, which no log keeps (the upstream is unreachable in tests).
	res := r.get(privacyCaller{name: "author", member: r.jia},
		api.GeocodePath+"?"+url.Values{"q": {jiaSearchTerm}, "city": {"testcity"}}.Encode())
	if res.Code != http.StatusServiceUnavailable {
		t.Errorf("place search: %d, want 503 from the unreachable upstream", res.Code)
	}
}

// send sends a request as member (nil: signed out), with the X-OSFM header on a POST, and returns the response.
func (r *privacyReview) send(member *core.Record, method, path string, body []byte) *httptest.ResponseRecorder {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), idscan.Timeout)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	req.RemoteAddr = idscan.ClientAddr()
	if member != nil {
		header, _ := sessionHeader(r.t, r.app, member)
		for k, v := range header {
			req.Header[k] = v
		}
	}
	if method != http.MethodGet {
		req.Header.Set(auth.CSRFHeader, "1")
		req.Header.Set("Content-Type", "application/json")
	}
	res := httptest.NewRecorder()
	r.h.ServeHTTP(res, req)
	if strings.HasPrefix(path, "/api/osfm/") {
		r.apiRequests++
	}
	return res
}

// post sends v as JSON to path as member and fails the test unless the response has status want.
func (r *privacyReview) post(member *core.Record, path string, v any, want int) []byte {
	r.t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		r.t.Fatal(err)
	}
	res := r.send(member, http.MethodPost, path, body)
	if res.Code != want {
		r.t.Fatalf("POST %s: %d, want %d: %s", path, res.Code, want, res.Body.String())
	}
	return res.Body.Bytes()
}

func (r *privacyReview) get(c privacyCaller, path string) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.send(c.member, http.MethodGet, path, nil)
}

// getJSON GETs path as c, checks the response like every other one (route names the route for the allowances of
// check) and decodes it into v; it fails the test unless the status is 200.
func (r *privacyReview) getJSON(c privacyCaller, route, path string, v any) {
	r.t.Helper()
	res := r.get(c, path)
	r.check(c, route, path, res)
	if res.Code != http.StatusOK {
		r.t.Fatalf("%s: GET %s: %d", c.name, path, res.Code)
	}
	decode(r.t, res.Body.Bytes(), v)
}

func decode(t *testing.T, body []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
}

// texts returns the strings of one of Jia's first recommendations that must not leak: its text, dishes, season and
// sources.
func texts(key string) []string {
	rec := jiaRecommendations[key]
	out := append([]string{rec.Text, rec.Season}, rec.Dishes...)
	for _, s := range rec.Sources {
		out = append(out, strings.TrimPrefix(s.URL, "https://"), s.Excerpt)
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// check checks one response of caller c to a GET of path (route is its route pattern) against the privacy invariants.
func (r *privacyReview) check(c privacyCaller, route, path string, res *httptest.ResponseRecorder) {
	t := r.t
	t.Helper()
	r.responses++
	body := res.Body.String()
	where := fmt.Sprintf("%s: GET %s (%d)", c.name, path, res.Code)
	isMaintainer := c.member != nil && c.member.Id == r.seeded.Maintainer.Id
	isJia := c.member != nil && c.member.Id == r.jia.Id
	own := isJia && (path == auth.MePath || strings.HasPrefix(path, auth.MePath+"/"))
	// The maintainer views that list members by uuid and main name (never by login name or pseudonym).
	memberViews := map[string]bool{"GET " + auth.MembersPath: true, "GET " + api.MemberTreePath: true,
		"GET " + auth.InvitesPath: true}
	// The maintainer's member views name members by uuid and main name.
	namedAsMember := isMaintainer && memberViews[route]
	seesHidden := isJia || isMaintainer
	layerExport := strings.HasPrefix(path, api.ExportPlacesPath) || strings.HasPrefix(path, api.ExportRecommendationsPath)

	forbid := func(why string, needles ...string) {
		t.Helper()
		for _, n := range needles {
			if n != "" && strings.Contains(body, n) {
				t.Errorf("%s: %s: the response contains %q", where, why, n)
			}
		}
	}

	// Jia's uuid and login name: only in Jia's own "me" responses, and the uuid in the maintainer's member views.
	if !own {
		forbid("Jia's login name", jiaLogin)
		if !namedAsMember {
			forbid("Jia's member uuid", jiaUUID)
		}
	}
	// Reporters, to anyone (privacy invariant 5); maintainers know them as members only.
	for _, rep := range r.reporters {
		forbid("a reporter's login name", rep.GetString("login_name"))
		if !namedAsMember {
			forbid("a reporter", rep.GetString(store.FieldUUID), rep.GetString("display_name"))
		}
	}
	// Editors are shown by role only: the maintainer who edited is not named to members.
	if !isMaintainer {
		forbid("the maintainer's uuid", r.seeded.Maintainer.GetString(store.FieldUUID))
	}
	// The private recommendation and the place only it makes exist: Jia's alone (C4, M2-Q3).
	if !isJia || layerExport {
		forbid("Jia's private recommendation", append(texts("private"), r.recs["private"], r.places["private"],
			jiaPlaces[2].name)...)
	}
	// The hidden recommendation: its author and the maintainers only, and never in a layer export (C6, D11).
	if !seesHidden || layerExport {
		forbid("the hidden recommendation", append(texts("reported"), r.recs["reported"])...)
	}

	if !json.Valid(res.Body.Bytes()) {
		return
	}
	var doc any
	if err := json.Unmarshal(res.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	// In one JSON object, the pseudonym never comes with the main name, the member's uuid or login name or their
	// external links (E2, E3). Jia's own "me" responses (the personal export) hold both, for Jia.
	if !own {
		forEachObjectWith(doc, jiaAlias, func(obj map[string]any) {
			for _, s := range stringsIn(obj) {
				for _, linked := range []string{jiaMain, jiaUUID, jiaLogin, "example.test/jia-link", jiaLinkName} {
					if strings.Contains(s, linked) {
						t.Errorf("%s: an object with the pseudonym also holds %q: %v", where, linked, obj)
					}
				}
			}
		})
	}
	// Revisions carry the editor's role and the content only: no editor, no signature kind, no visibility (C5).
	forEachObject(doc, func(obj map[string]any) {
		if _, ok := obj["editorRole"]; !ok {
			return
		}
		for k := range obj {
			if !slices.Contains([]string{"uuid", "createdAt", "editorRole", "content"}, k) {
				t.Errorf("%s: a revision has the field %q", where, k)
			}
		}
		content, _ := obj["content"].(map[string]any)
		for k := range content {
			if !slices.Contains([]string{"attitude", "text", "dishes", "timeSlots", "season", "sources", "visitedOn"},
				k) {
				t.Errorf("%s: a revision's content has the field %q", where, k)
			}
		}
	})
}

// forEachObject calls fn for every JSON object in v, nested ones included.
func forEachObject(v any, fn func(map[string]any)) {
	switch v := v.(type) {
	case map[string]any:
		fn(v)
		for _, child := range v {
			forEachObject(child, fn)
		}
	case []any:
		for _, child := range v {
			forEachObject(child, fn)
		}
	}
}

// forEachObjectWith calls fn for every JSON object in v that holds a string containing needle, directly or in a list
// of strings: the object the string describes.
func forEachObjectWith(v any, needle string, fn func(map[string]any)) {
	forEachObject(v, func(obj map[string]any) {
		for _, child := range obj {
			values := []any{child}
			if list, ok := child.([]any); ok {
				values = list
			}
			for _, value := range values {
				if s, ok := value.(string); ok && strings.Contains(s, needle) {
					fn(obj)
					return
				}
			}
		}
	})
}

// stringsIn returns every string in v and below.
func stringsIn(v any) []string {
	var out []string
	switch v := v.(type) {
	case string:
		out = append(out, v)
	case map[string]any:
		for k, child := range v {
			out = append(out, k)
			out = append(out, stringsIn(child)...)
		}
	case []any:
		for _, child := range v {
			out = append(out, stringsIn(child)...)
		}
	}
	return out
}

func cityMapPath(filters url.Values) string {
	q := url.Values{api.MapParamCity: {"testcity"}}
	for k, v := range filters {
		q[k] = v
	}
	return api.MapPlacesPath + "?" + q.Encode()
}

// shownCounts recounts a place card from the recommendations it lists: the ones not hidden (privacy invariant 4).
func shownCounts(card api.PlaceCard) (counts api.PlaceCounts, slots map[string]bool, names map[string]bool) {
	slots, names = map[string]bool{}, map[string]bool{}
	for _, rec := range card.Recommendations {
		if rec.Hidden != nil {
			continue
		}
		switch rec.Attitude {
		case domain.AttitudeMustTry:
			counts.MustTry++
		case domain.AttitudeGood:
			counts.Good++
		case domain.AttitudeOK:
			counts.OK++
		case domain.AttitudeAvoid:
			counts.Avoid++
		}
		for _, s := range rec.TimeSlots {
			slots[s] = true
		}
		if rec.DisplayName != "" {
			names[rec.DisplayName] = true
		}
	}
	return counts, slots, names
}

// recount checks, for caller c, that the map's places are exactly those whose card c may open, that every place's
// numbers and time slots are the recount of the recommendations its card lists (hidden ones not counted), and that
// every filter keeps exactly the places the recount says (A3, A4, privacy invariant 4).
func (r *privacyReview) recount(c privacyCaller) {
	t := r.t
	var list []api.MapPlace
	r.getJSON(c, "GET "+api.MapPlacesPath, cityMapPath(nil), &list)
	cards := map[string]api.PlaceCard{}
	type recounted struct {
		counts       api.PlaceCounts
		slots, names map[string]bool
	}
	got := map[string]recounted{}
	allSlots, allNames := map[string]bool{}, map[string]bool{}
	for _, p := range list {
		var card api.PlaceCard
		r.getJSON(c, "GET "+api.PlaceCardPath, memberPath(api.PlaceCardPath, p.UUID), &card)
		cards[p.UUID] = card
		if len(card.Recommendations) == 0 {
			t.Errorf("%s: place %s is on the map without a recommendation the caller sees", c.name, p.Name)
		}
		counts, slots, names := shownCounts(card)
		got[p.UUID] = recounted{counts, slots, names}
		if card.Counts != counts || p.Counts != counts {
			t.Errorf("%s: %s: card counts %+v, map counts %+v, recounted %+v", c.name, p.Name, card.Counts, p.Counts,
				counts)
		}
		if mapSlots := setOf(p.TimeSlots); !equalSets(mapSlots, slots) {
			t.Errorf("%s: %s: map time slots %v, recounted %v", c.name, p.Name, p.TimeSlots, sortedSet(slots))
		}
		for s := range slots {
			allSlots[s] = true
		}
		for n := range names {
			allNames[n] = true
		}
	}

	// Every other live place is not there for c at all.
	places, err := store.Query(r.app, store.Places).All()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range places {
		u := p.GetString(store.FieldUUID)
		if _, ok := cards[u]; ok {
			continue
		}
		res := r.get(c, memberPath(api.PlaceCardPath, u))
		r.check(c, "GET "+api.PlaceCardPath, memberPath(api.PlaceCardPath, u), res)
		if res.Code != http.StatusNotFound {
			t.Errorf("%s: the card of %s, which is not on the map: %d", c.name, p.GetString("name"), res.Code)
		}
	}

	// The filters keep what the recount says.
	filtered := func(filters url.Values, want func(recounted) bool) {
		t.Helper()
		var list []api.MapPlace
		r.getJSON(c, "GET "+api.MapPlacesPath, cityMapPath(filters), &list)
		gotSet := map[string]bool{}
		for _, p := range list {
			gotSet[p.UUID] = true
		}
		wantSet := map[string]bool{}
		for u, rc := range got {
			if want(rc) {
				wantSet[u] = true
			}
		}
		if !equalSets(gotSet, wantSet) {
			t.Errorf("%s: filter %v: places %v, recounted %v", c.name, filters, sortedSet(gotSet), sortedSet(wantSet))
		}
	}
	filtered(url.Values{api.MapParamMustTry: {"1"}}, func(rc recounted) bool { return rc.counts.MustTry > 0 })
	filtered(url.Values{api.MapParamNoAvoid: {"1"}}, func(rc recounted) bool { return rc.counts.Avoid == 0 })
	for _, slot := range domain.TimeSlots {
		filtered(url.Values{api.MapParamSlots: {slot}}, func(rc recounted) bool { return rc.slots[slot] })
	}
	var signatures []string
	r.getJSON(c, "GET "+api.SignaturesPath, api.SignaturesPath+"?city=testcity", &signatures)
	if !equalSets(setOf(signatures), allNames) {
		t.Errorf("%s: signatures %v, recounted %v", c.name, signatures, sortedSet(allNames))
	}
	for name := range allNames {
		filtered(url.Values{api.MapParamBy: {name}}, func(rc recounted) bool { return rc.names[name] })
	}
}

// checkSignatureFilter: filtering by Jia's main name never finds the places of Jia's pseudonym recommendations, nor
// the other way round (A3, E2); the hidden recommendation counts for neither.
func (r *privacyReview) checkSignatureFilter() {
	for _, c := range []privacyCaller{{"member", r.seeded.Member}, {"author", r.jia}, {"maintainer", r.seeded.Maintainer}} {
		for name, want := range map[string][]string{
			jiaMain:  {r.places["main"], r.places["edited"]},
			jiaAlias: {r.places["alias"]},
		} {
			if c.member.Id == r.jia.Id && name == jiaMain {
				want = append(want, r.places["private"]) // Jia's own private recommendation counts for Jia
			}
			var list []api.MapPlace
			r.getJSON(c, "GET "+api.MapPlacesPath, cityMapPath(url.Values{api.MapParamBy: {name}}), &list)
			got := []string{}
			for _, p := range list {
				got = append(got, p.UUID)
			}
			sort.Strings(got)
			sort.Strings(want)
			if !slices.Equal(got, want) {
				r.t.Errorf("%s: places signed %q: %v, want %v", c.name, name, got, want)
			}
		}
	}
}

// checkLogs waits for the request log of every request sent to /api/osfm/, then searches the request and application
// logs (PocketBase's log table, and what went to the default logger) for coordinates, search terms and
// recommendation texts (architecture §3.9).
func (r *privacyReview) checkLogs(appLog *lockedBuffer) {
	t := r.t
	var logs []*core.Log
	deadline := time.Now().Add(30 * time.Second)
	for {
		logs = nil
		if err := r.app.LogQuery().All(&logs); err != nil {
			t.Fatal(err)
		}
		requests := 0
		for _, l := range logs {
			if l.Data["type"] == "request" && strings.Contains(l.Message, " /api/osfm/") {
				requests++
			}
		}
		if requests >= r.apiRequests {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d request log entries for /api/osfm/, want %d", requests, r.apiRequests)
		}
		time.Sleep(200 * time.Millisecond)
	}

	secrets := []string{jiaSearchTerm, url.QueryEscape(jiaSearchTerm), jiaAliasRevisedText, maintainerEditedText,
		reportNote, "Test reset member's text"}
	for _, p := range jiaPlaces {
		secrets = append(secrets, p.rounded[0], p.rounded[1], p.name)
		secrets = append(secrets, texts(p.key)...)
	}
	var entries []string
	for _, l := range logs {
		data := map[string]any{}
		for k, v := range l.Data {
			if k != "execTime" { // a duration in milliseconds, which may happen to look like a coordinate
				data[k] = v
			}
		}
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		entry := l.Message + " " + string(raw)
		entries = append(entries, entry)
		if l.Data["type"] == "request" {
			if u, _ := l.Data["url"].(string); strings.Contains(u, "?") || strings.Contains(l.Message, "?") {
				t.Errorf("a request log entry keeps the query: %s", entry)
			}
			if l.Data["auth"] == store.Members && strings.HasPrefix(strings.TrimPrefix(l.Message, "GET "), "/tiles/") {
				t.Errorf("a member's tile request is in the request log: %s", entry)
			}
		}
	}
	entries = append(entries, strings.Split(appLog.String(), "\n")...)
	for _, entry := range entries {
		for _, s := range secrets {
			if strings.Contains(entry, s) {
				t.Errorf("a log entry holds %q: %s", s, entry)
			}
		}
	}
	t.Logf("%d log table entries and %d bytes of default log checked", len(logs), len(appLog.String()))
}

// lockedBuffer is a bytes.Buffer safe for concurrent writers.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureDefaultLog sends what goes to the default logger (slog's, and the standard library's log package) to a
// buffer for the rest of the test, and returns the buffer. The tests of this package do not run in parallel.
func captureDefaultLog(t *testing.T) *lockedBuffer {
	buf := &lockedBuffer{}
	prev, prevOut, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(buf), &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return buf
}

func setOf(list []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range list {
		out[s] = true
	}
	return out
}

func equalSets(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func sortedSet(s map[string]bool) []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestWriteRouteGuards is the permission review of T044 (N5) as a test: every state-changing OSFM route that needs a
// session is classified here. The routes of M2 carry a per-member budget, and the ones that remove members, change
// roles, leave the circle or hand out backups also require a fresh re-verification (auth.RequireFresh). A new route
// that is not classified fails the test. The CSRF header (X-OSFM) is required by the session middleware for every
// state-changing request, which the internal ID scan checks on every probe; request bodies are read through
// internal/api's readJSON with a size limit.
func TestWriteRouteGuards(t *testing.T) {
	_, _, _, osfmRoutes, _ := bootForScan(t)

	// The M2 routes, and whether they need a fresh re-verification besides the budget.
	guarded := map[string]bool{
		"POST " + api.PlacesPath:               false,
		"POST " + api.PlaceRecommendationsPath: false,
		"POST " + api.RecommendationPath:       false,
		"POST " + api.RecommendationDeletePath: false,
		"POST " + api.PlaceEditPath:            false,
		"POST " + api.PlaceDeletePath:          false,
		"POST " + api.ReportPath:               false,
		"POST " + api.HidePath:                 false,
		"POST " + api.UnhidePath:               false,
		"POST " + api.ResolvePath:              false,
		"POST " + api.RevealAuthorPath:         true,
		"POST " + api.InstancePath:             false,
		"POST " + api.ProfilePath:              false,
		"POST " + api.NoticesReadPath:          false,
		"POST " + api.LeavePath:                true,
		"POST " + api.InvitePermissionPath:     false,
		"POST " + api.InviteEarlyPath:          false,
		"POST " + api.MemberRemovePath:         true,
		"POST " + api.BranchPath:               true,
		"POST " + api.MemberRolePath:           true,
		"POST " + api.BackupsPath:              true,
		"POST " + api.BackupDeletePath:         true,
		"POST " + auth.InvitesPath:             false,
		"POST " + auth.InviteRevokePath:        false,
		// Reads that cost more than a page, or hand out the whole database.
		"GET " + api.BackupPath:                true,
		"GET " + api.ExportPlacesPath:          false,
		"GET " + api.ExportRecommendationsPath: false,
		"GET " + api.PersonalExportPath:        false,
		"GET " + api.GeocodePath:               false,
	}
	// State-changing routes without a per-member budget, and why.
	exempt := map[string]string{
		// A read: it changes nothing and only maintainers may call it.
		"POST " + api.BranchPreviewPath: "read-only preview, maintainers only",
		// M1's session and credential routes (T006–T012): the sign-in rate limits per client, and a fresh
		// re-verification where a credential changes.
		"POST " + auth.LogoutPath:                 "M1",
		"POST " + auth.MeVerifyPath:               "M1",
		"POST " + auth.MeVerifyPasskeyOptionsPath: "M1",
		"POST " + auth.MeVerifyPasskeyPath:        "M1",
		"POST " + auth.MePasskeyRenamePath:        "M1",
		"POST " + auth.MePasskeyOptionsPath:       "M1",
		"POST " + auth.MePasskeysPath:             "M1",
		"POST " + auth.MePasskeyRemovePath:        "M1",
		"POST " + auth.MePasswordStartPath:        "M1",
		"POST " + auth.MePasswordConfirmPath:      "M1",
		"POST " + auth.MePasswordRemovePath:       "M1",
		"POST " + auth.MePasswordChangePath:       "M1",
		"POST " + auth.MeTOTPStartPath:            "M1",
		"POST " + auth.MeTOTPConfirmPath:          "M1",
		"POST " + auth.MeRecoveryCodesPath:        "M1",
		"POST " + auth.ResetLinksPath:             "M1",
		"POST " + auth.ResetLinkRevokePath:        "M1",
		"POST " + auth.SetupCompletePath:          "M1",
	}

	isBudget := func(id string) bool { return strings.HasSuffix(id, "Budget") } // the ids of every per-member budget
	seen := map[string]bool{}
	for _, route := range osfmRoutes {
		key := route.String()
		fresh, isGuarded := guarded[key]
		switch {
		case isGuarded:
			seen[key] = true
			if !slices.ContainsFunc(route.Middlewares, isBudget) {
				t.Errorf("%s has no per-member budget (middlewares %v)", key, route.Middlewares)
			}
			if fresh && !slices.Contains(route.Middlewares, auth.RequireFreshMiddlewareID) {
				t.Errorf("%s does not require a fresh re-verification (middlewares %v)", key, route.Middlewares)
			}
		case exempt[key] != "":
			seen[key] = true
		case route.Method == http.MethodGet || publicRoutes[key] || !strings.HasPrefix(route.Path, "/api/osfm/"):
		default:
			t.Errorf("state-changing route %s is not classified: give it a per-member budget and add it to guarded, "+
				"or add it to exempt with the reason", key)
		}
	}
	for key := range guarded {
		if !seen[key] {
			t.Errorf("guarded has %s, which is not registered", key)
		}
	}
	for key := range exempt {
		if !seen[key] {
			t.Errorf("exempt has %s, which is not registered", key)
		}
	}
}

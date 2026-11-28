package main

import (
	"net/http"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/idscan"
)

// The internal ID scan's probes of editing, revisions and deleting (internal/api/recommendations.go, T031). Add a
// probe for every route the feature registers, with the routes only maintainers may use in maintainerOnly; see
// registerProbes.
//
// The identities run one after another, in any order, on the same instance, so every probe answers the same whichever
// ran first: edits succeed again and again, each identity deletes only a private recommendation of their own (the
// other gets 404 before and after), and only the maintainer reaches the place deletion.
func init() {
	const missing = "0190a1b2-0000-7000-8000-00000000ffff"
	const rec = `{"attitude":"must_try","text":"Test edited probe text","dishes":["Test dish"],"timeSlots":["dinner"],` +
		`"season":"Test season","visitedOn":"2026-01-02",` +
		`"sources":[{"url":"https://example.test/edited","kind":"note","excerpt":"Test edited words"}]}`
	registerProbes(probeSet{
		probes: map[string][]idscan.Request{
			// The author or a maintainer.
			"POST " + api.RecommendationPath: {
				// The seeded member's pseudonym recommendation: an author's edit and a maintainer's.
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, idscan.MemberRecommendationUUID),
					Header: csrfHeader, Body: rec, Status: http.StatusOK},
				// The visibility is the author's alone.
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, idscan.MemberRecommendationUUID),
					Header: csrfHeader, Body: `{"attitude":"good","text":"Test probe text","visibility":"circle"}`,
					Status: http.StatusForbidden, MemberStatus: http.StatusOK},
				// The signature kind is nobody's to change.
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, idscan.MemberRecommendationUUID),
					Header: csrfHeader, Body: `{"attitude":"good","text":"Test probe text","displayAs":"main"}`,
					Status: http.StatusBadRequest},
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, idscan.MemberRecommendationUUID),
					Header: csrfHeader, Body: `{"attitude":"good","text":" "}`, Status: http.StatusBadRequest},
				// Someone else's: maintainers edit it (the hidden one stays hidden), members may not.
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, idscan.BakeryRecommendationUUID),
					Header: csrfHeader, Body: rec, Status: http.StatusOK, MemberStatus: http.StatusForbidden},
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, idscan.HiddenRecommendationUUID),
					Header: csrfHeader, Body: rec, Status: http.StatusOK, MemberStatus: http.StatusNotFound},
				// A private one: its author edits it; for anybody else it is not there.
				{Method: http.MethodPost, Header: csrfHeader, Body: rec, Status: http.StatusNotFound,
					Path:         memberPath(api.RecommendationPath, idscan.MemberSecretRecommendationUUID),
					MemberStatus: http.StatusOK},
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, missing), Header: csrfHeader,
					Body: rec, Status: http.StatusNotFound},
				{Method: http.MethodPost, Path: memberPath(api.RecommendationPath, "x"), Header: csrfHeader,
					Body: rec, Status: http.StatusNotFound},
			},
			// Everybody who may see the recommendation.
			"GET " + api.RecommendationRevisionsPath: {
				{Path: memberPath(api.RecommendationRevisionsPath, idscan.MemberRecommendationUUID), Status: http.StatusOK},
				{Path: memberPath(api.RecommendationRevisionsPath, idscan.HiddenRecommendationUUID), Status: http.StatusOK,
					MemberStatus: http.StatusNotFound},
				{Path: memberPath(api.RecommendationRevisionsPath, idscan.MemberSecretRecommendationUUID),
					Status: http.StatusNotFound, MemberStatus: http.StatusOK},
				{Path: memberPath(api.RecommendationRevisionsPath, missing), Status: http.StatusNotFound},
			},
			// The author only.
			"POST " + api.RecommendationDeletePath: {
				{Method: http.MethodPost, Path: memberPath(api.RecommendationDeletePath, idscan.BakeryRecommendationUUID),
					Header: csrfHeader, Status: http.StatusForbidden},
				{Method: http.MethodPost, Header: csrfHeader, Status: http.StatusNotFound, MemberStatus: http.StatusOK,
					Path: memberPath(api.RecommendationDeletePath, idscan.MemberPrivateRecommendationUUID)},
				{Method: http.MethodPost, Header: csrfHeader, Status: http.StatusOK, MemberStatus: http.StatusNotFound,
					Path: memberPath(api.RecommendationDeletePath, idscan.MaintainerPrivateRecommendationUUID)},
				{Method: http.MethodPost, Path: memberPath(api.RecommendationDeletePath, missing), Header: csrfHeader,
					Status: http.StatusNotFound},
			},
			// Every member who may see the place.
			"POST " + api.PlaceEditPath: {
				{Method: http.MethodPost, Path: memberPath(api.PlaceEditPath, idscan.PlaceUUID), Header: csrfHeader,
					Status: http.StatusOK, Body: `{"name":"Test Noodle Bar","aliases":["Test Noodles"],"lat":31.2312345,` +
						`"lon":121.4712345,"sourceCoord":{"crs":"wgs84","source":"crosshair"},"precision":"approx",` +
						`"positionNote":"Test note","category":"restaurant","cuisine":["noodle"],` +
						`"landmark":{"type":"place","place":"` + idscan.UnrecommendedPlaceUUID + `"}}`},
				// Back from the landmark to the place: a cycle.
				{Method: http.MethodPost, Path: memberPath(api.PlaceEditPath, idscan.UnrecommendedPlaceUUID),
					Header: csrfHeader, Status: http.StatusBadRequest,
					Body: `{"landmark":{"type":"place","place":"` + idscan.PlaceUUID + `"}}`},
				{Method: http.MethodPost, Path: memberPath(api.PlaceEditPath, idscan.PlaceUUID), Header: csrfHeader,
					Status: http.StatusBadRequest, Body: `{"lat":48.1,"lon":11.5}`},
				{Method: http.MethodPost, Path: memberPath(api.PlaceEditPath, missing), Header: csrfHeader,
					Status: http.StatusNotFound, Body: `{"name":"Test"}`},
			},
			// Maintainers only.
			"POST " + api.PlaceDeletePath: {
				{Method: http.MethodPost, Path: memberPath(api.PlaceDeletePath, idscan.DoomedPlaceUUID),
					Header: csrfHeader, Status: http.StatusBadRequest, Body: `{"reason":" "}`},
				{Method: http.MethodPost, Path: memberPath(api.PlaceDeletePath, idscan.DoomedPlaceUUID),
					Header: csrfHeader, Status: http.StatusOK, Body: `{"reason":"Test reason"}`},
				{Method: http.MethodPost, Path: memberPath(api.PlaceDeletePath, idscan.DoomedPlaceUUID),
					Header: csrfHeader, Status: http.StatusNotFound, Body: `{"reason":"Test reason"}`},
			},
		},
		maintainerOnly: []string{"POST " + api.PlaceDeletePath},
	})
}

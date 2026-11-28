package main

import (
	"net/http"

	"github.com/EatWell-Studio/OSFM/internal/api"
	"github.com/EatWell-Studio/OSFM/internal/idscan"
)

// The internal ID scan's probes of leaving the circle (internal/api/leave.go, T038). Add a probe for every route the
// feature registers, with the routes only maintainers may use in maintainerOnly; see registerProbes.
//
// Leaving is for every member. The member identity's successful probe is sent by the seeded leaving member instead
// (MemberSession), so that the member identity stays in the circle for the other probes; the maintainer identity is
// the only maintainer and gets 409. The scan's sessions are fresh, so the probes reach the handler.
func init() {
	registerProbes(probeSet{
		probes: map[string][]idscan.Request{
			"POST " + api.LeavePath: {
				{Method: http.MethodPost, Path: api.LeavePath, Header: csrfHeader, Body: `{"recommendations":"x"}`,
					Status: http.StatusBadRequest},
				{Method: http.MethodPost, Path: api.LeavePath, Header: csrfHeader, Body: `{"recommendations":"delete"}`,
					Status: http.StatusConflict, MemberStatus: http.StatusOK, MemberSession: idscan.LeavingMemberUUID},
			},
		},
	})
}

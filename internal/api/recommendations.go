package api

import (
	"database/sql"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"

	"github.com/EatWell-Studio/OSFM/internal/auth"
	"github.com/EatWell-Studio/OSFM/internal/domain"
	"github.com/EatWell-Studio/OSFM/internal/settings"
	"github.com/EatWell-Studio/OSFM/internal/store"
)

// Editing, revisions and deleting (C5, C6, B4; M2-Q2, M2-Q4, M2-Q9), T031:
//
//   - POST [RecommendationPath]: the author or a maintainer replaces a recommendation's content ([RecommendationInput]
//     without displayAs: the signature kind never changes, M2-Q2). Only the author may send a visibility; a maintainer
//     who does gets 403, and one who may not see the recommendation (someone else's private one) 404, as anybody.
//     When the content changes, a revision with the content as it was before is written in the same transaction, for
//     every edit by the author or a maintainer (architecture §3.4). A maintainer's edit also sets
//     edited_by_maintainer_at, writes the author a notice (domain.NoticeMaintainerEdited) and the audit log
//     [AuditRecommendationEdit]. The hidden state is left as it is: a hidden recommendation the author edits stays
//     hidden. An edit that changes nothing writes nothing.
//   - GET [RecommendationRevisionsPath]: the revisions of a recommendation, for everybody who may see it (C5), newest
//     first: when, the editor's role and the content before that edit. Never the editor, the signature kind or the
//     visibility (privacy invariants 2, 5). Revisions are never changed (the store hooks refuse it) and have no delete
//     route; they go only with their recommendation.
//   - POST [RecommendationDeletePath]: the author deletes their recommendation as every deletion does
//     (store.DeleteRecommendation, M2-Q9). Nobody else may (403, maintainers included: a maintainer deletes a violation
//     only in the review, reports.go).
//   - POST [PlaceEditPath]: a member who may see a place changes its fields (M2-Q4): the fields the request carries,
//     checked as a new place's (domain.NormalizePlace). New coordinates must be inside a city and replace the source
//     coordinates; a landmark place must be one the member may see, and the landmarks must not form a cycle
//     ([CodeLandmarkCycle]). Who changed what is recorded only in the audit log ([AuditPlaceEdit]); places carry no
//     member fields.
//   - POST [PlaceDeletePath] (maintainers): soft-deletes a place, with a reason (M2-Q4), audit [AuditPlaceDelete]. Its
//     recommendations stay as they are; nobody sees them any more (a deleted place's recommendations are not visible).

// Routes of this feature.
const (
	// RecommendationPath is POST: an edit of the recommendation {uuid} ([RecommendationInput] → [RecommendationView]).
	RecommendationPath = "/api/osfm/recommendations/{uuid}"
	// RecommendationRevisionsPath is GET: the revisions of the recommendation {uuid} ([RecommendationRevisions]).
	RecommendationRevisionsPath = "/api/osfm/recommendations/{uuid}/revisions"
	// RecommendationDeletePath is POST, without a body: the author deletes the recommendation {uuid}
	// ([DeletedRecommendation]).
	RecommendationDeletePath = "/api/osfm/recommendations/{uuid}/delete"
	// PlaceEditPath is POST: changes of the place {uuid}'s fields ([EditPlaceRequest] → [PlaceCard]). GET of the same
	// path is the card (map.go).
	PlaceEditPath = "/api/osfm/places/{uuid}"
	// PlaceDeletePath is POST (maintainers): deletes the place {uuid} ([DeletePlaceRequest] → [DeletedPlace]).
	PlaceDeletePath = "/api/osfm/places/{uuid}/delete"
)

// Error codes of this feature, besides invalid_request (with the field, [InvalidField]), outside_cities, not_found and
// forbidden.
const (
	// CodeLandmarkCycle (400): the landmark place is the place itself, or its landmarks lead back to it.
	CodeLandmarkCycle = "landmark_cycle"
)

// Audit log actions of this feature.
const (
	// AuditRecommendationEdit: a maintainer edited someone's recommendation (details: fields, the content fields that
	// changed). The author's own edits are not audited: the revisions keep them.
	AuditRecommendationEdit = "recommendations.edit"
	// AuditPlaceEdit: a member changed a place's fields (details: fields, the fields that changed; never the values).
	AuditPlaceEdit = "places.edit"
	// AuditPlaceDelete: a maintainer deleted a place (details: reason).
	AuditPlaceDelete = "places.delete"
)

// Editor roles of a revision ([Revision].EditorRole): the values of recommendation_revisions.editor_role.
const (
	EditorRoleAuthor     = "author"
	EditorRoleMaintainer = "maintainer"
)

// LandmarkNone is the landmark type of an [EditPlaceRequest] that removes the place's landmark.
const LandmarkNone = "none"

// MaxPlaceDeleteReasonLength is the limit of the reason of a place's deletion, in characters.
const MaxPlaceDeleteReasonLength = 500

// Place fields as [AuditPlaceEdit] lists them: the names of the request (the coordinates are one field).
const (
	PlaceFieldName         = "name"
	PlaceFieldAliases      = "aliases"
	PlaceFieldCoordinates  = "coordinates"
	PlaceFieldPrecision    = "precision"
	PlaceFieldPositionNote = "positionNote"
	PlaceFieldLandmark     = "landmark"
	PlaceFieldCategory     = "category"
	PlaceFieldCuisine      = "cuisine"
)

// RecommendationRevisions is GET [RecommendationRevisionsPath]: the revisions, newest first.
type RecommendationRevisions struct {
	Revisions []Revision `json:"revisions"`
}

// Revision is one edit of a recommendation: when, by whom as a role, and the content as it was before the edit. The
// current content is the recommendation itself; the oldest revision holds the content as it was first written.
type Revision struct {
	UUID      string    `json:"uuid"`
	CreatedAt time.Time `json:"createdAt"`
	// EditorRole is EditorRoleAuthor or EditorRoleMaintainer; never who.
	EditorRole string          `json:"editorRole"`
	Content    RevisionContent `json:"content"`
}

// RevisionContent is a recommendation's content as a revision keeps it: no signature, no signature kind, no
// visibility.
type RevisionContent struct {
	Attitude  string   `json:"attitude"`
	Text      string   `json:"text"`
	Dishes    []string `json:"dishes"`
	TimeSlots []string `json:"timeSlots"`
	Season    string   `json:"season"`
	Sources   []Source `json:"sources"`
	// VisitedOn is YYYY-MM-DD; empty when not given.
	VisitedOn string `json:"visitedOn,omitempty"`
}

// DeletedRecommendation is the response of POST [RecommendationDeletePath].
type DeletedRecommendation struct {
	Recommendation string `json:"recommendation"`
}

// EditPlaceRequest is the body of POST [PlaceEditPath]: the fields to change, each as in [CreatePlaceRequest]; a
// field left out stays as it is. Lat and Lon go together; SourceCoord says how new coordinates were entered.
type EditPlaceRequest struct {
	Name         *string   `json:"name,omitempty"`
	Aliases      *[]string `json:"aliases,omitempty"`
	Lat          *float64  `json:"lat,omitempty"`
	Lon          *float64  `json:"lon,omitempty"`
	Precision    *string   `json:"precision,omitempty"`
	PositionNote *string   `json:"positionNote,omitempty"`
	// Landmark replaces the landmark; {type: "none"} (LandmarkNone) removes it.
	Landmark    *LandmarkInput    `json:"landmark,omitempty"`
	Category    *string           `json:"category,omitempty"`
	Cuisine     *[]string         `json:"cuisine,omitempty"`
	SourceCoord *SourceCoordInput `json:"sourceCoord,omitempty"`
}

// DeletePlaceRequest is the body of POST [PlaceDeletePath].
type DeletePlaceRequest struct {
	// Reason is for the audit log; required, at most MaxPlaceDeleteReasonLength characters.
	Reason string `json:"reason"`
}

// DeletedPlace is the response of POST [PlaceDeletePath].
type DeletedPlace struct {
	Place string `json:"place"`
}

func registerRecommendations(se *core.ServeEvent, s *server) {
	se.Router.POST(RecommendationPath, handleEditRecommendation).Bind(s.WriteBudget())
	se.Router.GET(RecommendationRevisionsPath, handleRevisions)
	se.Router.POST(RecommendationDeletePath, handleDeleteRecommendation).Bind(s.WriteBudget())
	se.Router.POST(PlaceEditPath, handleEditPlace).Bind(s.WriteBudget())
	se.Router.POST(PlaceDeletePath, handleDeletePlace).Bind(MaintainersOnly(), s.WriteBudget())
}

// errForbidden: the caller may see the object but may not do this (403).
var errForbidden = errors.New("api: forbidden")

// errLandmarkCycle: the landmarks would form a cycle.
var errLandmarkCycle = errors.New("api: landmark cycle")

// answerEdit answers an error of this feature's transactions: 403 for errForbidden and errNotMaintainer, 404 for
// sql.ErrNoRows, 400 for a landmark that is not visible or forms a cycle, 500 otherwise.
func answerEdit(e *core.RequestEvent, err error) error {
	switch {
	case errors.Is(err, errForbidden), errors.Is(err, errNotMaintainer):
		return forbidden(e)
	case errors.Is(err, sql.ErrNoRows):
		return notFound(e)
	case errors.Is(err, errLandmarkHidden):
		return invalidField(e, "landmark.place")
	case errors.Is(err, errLandmarkCycle):
		return failWith(e, http.StatusBadRequest, CodeLandmarkCycle, "The landmarks would form a cycle.",
			map[string]any{"field": "landmark.place"})
	default:
		return e.InternalServerError("", err)
	}
}

func handleEditRecommendation(e *core.RequestEvent) error {
	id, ok := pathUUID(e, "uuid")
	if !ok {
		return notFound(e)
	}
	var req RecommendationInput
	if err := readJSON(e, &req, DefaultMaxBody); err != nil {
		return requestError(e, err)
	}
	if req.DisplayAs != "" {
		return invalidField(e, "displayAs") // fixed once created (M2-Q2), whatever the value
	}
	v := ViewerOf(e)
	editor := auth.CurrentMember(e)
	var rec *core.Record
	var invalid error
	err := e.App.RunInTransaction(func(tx core.App) error {
		var err error
		if rec, err = findVisible(tx, v, id); err != nil {
			return err
		}
		role := EditorRoleAuthor
		if !v.IsAuthor(rec.GetString("author")) {
			if !v.Maintainer {
				return errForbidden
			}
			if err := checkStillMaintainer(tx, editor); err != nil {
				return err
			}
			if req.Visibility != "" {
				return errForbidden // only the author decides who sees it (C4)
			}
			role = EditorRoleMaintainer
		}
		draft := recommendationDraft(req)
		draft.DisplayAs = rec.GetString("display_as")
		if draft.Visibility == "" {
			draft.Visibility = rec.GetString("visibility")
		}
		// The signature kind is the stored one and does not change, so whether the author has a pseudonym does not
		// matter here (a pseudonym in use cannot be cleared).
		draft, err = domain.NormalizeRecommendation(draft, true, time.Now())
		if err != nil {
			invalid = err
			return err
		}
		before := store.SnapshotOf(rec)
		visibilityChanged := draft.Visibility != rec.GetString("visibility")
		setRecommendationContent(rec, draft)
		rec.Set("visibility", draft.Visibility)
		changed := changedContent(before, store.SnapshotOf(rec))
		if len(changed) == 0 && !visibilityChanged {
			return nil
		}
		if len(changed) > 0 {
			revision, err := newRecord(tx, store.RecommendationRevisions)
			if err != nil {
				return err
			}
			revision.Load(map[string]any{"recommendation": rec.Id, "editor_role": role, "editor": editor.Id,
				"snapshot": before})
			if err := tx.Save(revision); err != nil {
				return err
			}
		}
		if role == EditorRoleMaintainer {
			rec.Set("edited_by_maintainer_at", types.NowDateTime())
		}
		if err := tx.Save(rec); err != nil {
			return err
		}
		if role != EditorRoleMaintainer {
			return nil
		}
		if err := notifyAuthor(tx, rec, domain.NoticeMaintainerEdited); err != nil {
			return err
		}
		return store.WriteAudit(tx, editor, AuditRecommendationEdit, store.Recommendations, id,
			map[string]any{"fields": changed})
	})
	var fe *domain.FieldError
	switch {
	case errors.As(invalid, &fe):
		return validationError(e, invalid, "")
	case err != nil:
		return answerEdit(e, err)
	}
	return respondView(e, v, rec)
}

// setRecommendationContent sets the content fields of the recommendation record r to rec, checked by
// domain.NormalizeRecommendation.
func setRecommendationContent(r *core.Record, rec domain.RecommendationDraft) {
	sources := make([]map[string]any, 0, len(rec.Sources))
	for _, s := range rec.Sources {
		src := map[string]any{"kind": s.Kind}
		if s.URL != "" {
			src["url"] = s.URL
		}
		if s.Excerpt != "" {
			src["excerpt"] = s.Excerpt
		}
		sources = append(sources, src)
	}
	r.Set("attitude", rec.Attitude)
	r.Set("text", rec.Text)
	r.Set("dishes", rec.Dishes)
	r.Set("time_slots", rec.TimeSlots)
	r.Set("season", rec.Season)
	r.Set("sources", sources)
	if rec.VisitedOn != "" {
		r.Set("visited_on", rec.VisitedOn+" 00:00:00.000Z")
	} else {
		r.Set("visited_on", "")
	}
}

// changedContent returns the content fields (by their names in the API) that differ between two snapshots.
func changedContent(before, after store.RevisionSnapshot) []string {
	changed := []string{}
	for _, f := range []struct {
		name string
		x, y any
	}{
		{"attitude", before.Attitude, after.Attitude},
		{"text", before.Text, after.Text},
		{"dishes", before.Dishes, after.Dishes},
		{"timeSlots", before.TimeSlots, after.TimeSlots},
		{"season", before.Season, after.Season},
		{"sources", before.Sources, after.Sources},
		{"visitedOn", before.VisitedOn, after.VisitedOn},
	} {
		if !reflect.DeepEqual(f.x, f.y) {
			changed = append(changed, f.name)
		}
	}
	return changed
}

func handleRevisions(e *core.RequestEvent) error {
	id, ok := pathUUID(e, "uuid")
	if !ok {
		return notFound(e)
	}
	revisions, err := LoadRevisions(e.App, ViewerOf(e), id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return notFound(e)
	case err != nil:
		return e.InternalServerError("", err)
	}
	return respond(e, http.StatusOK, revisions)
}

// LoadRevisions returns the revisions of the recommendation with the uuid id, newest first, or an error wrapping
// sql.ErrNoRows when v may not see such a recommendation.
func LoadRevisions(app core.App, v domain.Viewer, id string) (RecommendationRevisions, error) {
	rec, err := findVisible(app, v, id)
	if err != nil {
		return RecommendationRevisions{}, err
	}
	records, err := store.Query(app, store.RecommendationRevisions).Where(dbx.HashExp{"recommendation": rec.Id}).
		OrderBy(store.FieldCreated+" DESC", store.FieldUUID+" DESC").All()
	if err != nil {
		return RecommendationRevisions{}, err
	}
	out := RecommendationRevisions{Revisions: make([]Revision, 0, len(records))}
	for _, r := range records {
		s := store.ReadSnapshot(r)
		content := RevisionContent{Attitude: s.Attitude, Text: s.Text, Dishes: s.Dishes, TimeSlots: s.TimeSlots,
			Season: s.Season, Sources: make([]Source, 0, len(s.Sources)), VisitedOn: s.VisitedOn}
		for _, src := range s.Sources {
			content.Sources = append(content.Sources, Source{URL: src.URL, Kind: src.Kind, Excerpt: src.Excerpt})
		}
		role := r.GetString("editor_role")
		if role != EditorRoleMaintainer {
			role = EditorRoleAuthor
		}
		out.Revisions = append(out.Revisions, Revision{UUID: r.GetString(store.FieldUUID),
			CreatedAt: r.GetDateTime(store.FieldCreated).Time().UTC(), EditorRole: role, Content: content})
	}
	return out, nil
}

func handleDeleteRecommendation(e *core.RequestEvent) error {
	id, ok := pathUUID(e, "uuid")
	if !ok {
		return notFound(e)
	}
	v := ViewerOf(e)
	err := e.App.RunInTransaction(func(tx core.App) error {
		rec, err := findVisible(tx, v, id)
		if err != nil {
			return err
		}
		if !v.IsAuthor(rec.GetString("author")) {
			return errForbidden // the author only (C6); a maintainer deletes a violation in the review
		}
		return store.DeleteRecommendation(tx, rec)
	})
	if err != nil {
		return answerEdit(e, err)
	}
	return respond(e, http.StatusOK, DeletedRecommendation{Recommendation: id})
}

func handleEditPlace(e *core.RequestEvent) error {
	id, ok := pathUUID(e, "uuid")
	if !ok {
		return notFound(e)
	}
	var req EditPlaceRequest
	if err := readJSON(e, &req, DefaultMaxBody); err != nil {
		return requestError(e, err)
	}
	switch {
	case req.Lat != nil && req.Lon == nil:
		return invalidField(e, "lon")
	case req.Lon != nil && req.Lat == nil:
		return invalidField(e, "lat")
	}
	inst, err := settingsCities(e.App)
	if err != nil {
		return e.InternalServerError("", err)
	}
	v := ViewerOf(e)
	member := auth.CurrentMember(e)
	var invalid error
	err = e.App.RunInTransaction(func(tx core.App) error {
		place, err := store.VisiblePlaces(tx, v).Where(dbx.HashExp{store.Places + "." + store.FieldUUID: id}).One()
		if err != nil {
			return err
		}
		current := placeDraftOf(place)
		draft := current
		applyPlaceEdit(&draft, req)
		cities := inst
		moved := req.Lat != nil &&
			(store.RoundCoord(*req.Lat) != current.Lat || store.RoundCoord(*req.Lon) != current.Lon)
		if !moved {
			// The coordinates stay as they are, even if the instance's cities have changed since.
			draft.Lat, draft.Lon = current.Lat, current.Lon
			cities = append(slices.Clone(inst), domain.Bounds{current.Lon, current.Lat, current.Lon, current.Lat})
		}
		next, coord, err := domain.NormalizePlace(draft, cities, store.IsUUID)
		if err != nil {
			invalid = err
			return err
		}
		if req.Landmark != nil && next.Landmark != nil && next.Landmark.Type == domain.LandmarkPlace {
			if err := checkLandmark(tx, v, place, next.Landmark.PlaceUUID); err != nil {
				return err
			}
		}
		changed := changedPlaceFields(current, next, moved)
		if len(changed) == 0 {
			return nil
		}
		place.Set("name", next.Name)
		place.Set("aliases", next.Aliases)
		place.Set("precision", next.Precision)
		place.Set("position_note", next.PositionNote)
		place.Set("category", next.Category)
		place.Set("cuisine", next.Cuisine)
		if slices.Contains(changed, PlaceFieldLandmark) {
			place.Set("landmark", storedLandmarkValue(next.Landmark))
		}
		if moved {
			place.Set("lat", next.Lat)
			place.Set("lon", next.Lon)
			place.Set("source_coord", map[string]any{"lat": coord.Lat, "lon": coord.Lon, "crs": coord.CRS,
				"source": coord.Source})
		}
		if err := tx.Save(place); err != nil {
			return err
		}
		return store.WriteAudit(tx, member, AuditPlaceEdit, store.Places, id, map[string]any{"fields": changed})
	})
	var fe *domain.FieldError
	switch {
	case errors.As(invalid, &fe):
		return validationError(e, invalid, "")
	case err != nil:
		return answerEdit(e, err)
	}
	card, err := LoadPlaceCard(e.App, v, id)
	if err != nil {
		return e.InternalServerError("", err)
	}
	return respond(e, http.StatusOK, card)
}

// settingsCities returns the bounding boxes of the instance's cities.
func settingsCities(app core.App) ([]domain.Bounds, error) {
	inst, err := settings.Load(app)
	if err != nil {
		return nil, err
	}
	cities := make([]domain.Bounds, 0, len(inst.Cities))
	for _, c := range inst.Cities {
		cities = append(cities, domain.Bounds(c.BBox))
	}
	return cities, nil
}

// placeDraftOf returns the place record p as a draft, with its landmark as stored (whoever may see the landmark place).
func placeDraftOf(p *core.Record) domain.PlaceDraft {
	d := domain.PlaceDraft{Name: p.GetString("name"), Aliases: stringList(p, "aliases"), Lat: p.GetFloat("lat"),
		Lon: p.GetFloat("lon"), Precision: p.GetString("precision"), PositionNote: p.GetString("position_note"),
		Category: p.GetString("category"), Cuisine: stringList(p, "cuisine")}
	var l storedLandmark
	if err := p.UnmarshalJSONField("landmark", &l); err == nil {
		switch l.Type {
		case domain.LandmarkPlace:
			id := l.PlaceUUID
			if id == "" {
				id = l.Place
			}
			if store.IsUUID(id) {
				d.Landmark = &domain.Landmark{Type: domain.LandmarkPlace, PlaceUUID: id}
			}
		case domain.LandmarkText:
			d.Landmark = &domain.Landmark{Type: domain.LandmarkText, Text: l.Text}
		}
	}
	return d
}

// applyPlaceEdit sets the fields req carries on d.
func applyPlaceEdit(d *domain.PlaceDraft, req EditPlaceRequest) {
	if req.Name != nil {
		d.Name = *req.Name
	}
	if req.Aliases != nil {
		d.Aliases = *req.Aliases
	}
	if req.Lat != nil && req.Lon != nil {
		d.Lat, d.Lon = *req.Lat, *req.Lon
	}
	if req.Precision != nil {
		d.Precision = *req.Precision
	}
	if req.PositionNote != nil {
		d.PositionNote = *req.PositionNote
	}
	if l := req.Landmark; l != nil {
		if l.Type == LandmarkNone {
			d.Landmark = nil
		} else {
			d.Landmark = &domain.Landmark{Type: l.Type, PlaceUUID: l.Place, Text: l.Text}
		}
	}
	if req.Category != nil {
		d.Category = *req.Category
	}
	if req.Cuisine != nil {
		d.Cuisine = *req.Cuisine
	}
	if sc := req.SourceCoord; sc != nil {
		d.CRS, d.CoordSource = sc.CRS, sc.Source
	}
}

// checkLandmark checks that the place with uuid landmark may be place's landmark: v may see it, it is not place, and
// following the landmarks from it (through the live places, whoever may see them) does not lead back to place.
func checkLandmark(tx core.App, v domain.Viewer, place *core.Record, landmark string) error {
	self := place.GetString(store.FieldUUID)
	if landmark == self {
		return errLandmarkCycle
	}
	if _, err := store.VisiblePlaces(tx, v).Where(dbx.HashExp{store.Places + "." + store.FieldUUID: landmark}).One(); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errLandmarkHidden
		}
		return err
	}
	seen := map[string]bool{}
	for next := landmark; next != "" && !seen[next]; {
		if next == self {
			return errLandmarkCycle
		}
		seen[next] = true
		p, err := store.Query(tx, store.Places).Where(dbx.HashExp{store.Places + "." + store.FieldUUID: next}).One()
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		next = ""
		if l := placeDraftOf(p).Landmark; l != nil && l.Type == domain.LandmarkPlace {
			next = l.PlaceUUID
		}
	}
	return nil
}

// changedPlaceFields returns the fields (PlaceField*) that differ between the place as stored and as normalized.
func changedPlaceFields(current, next domain.PlaceDraft, moved bool) []string {
	changed := []string{}
	add := func(field string, differs bool) {
		if differs {
			changed = append(changed, field)
		}
	}
	add(PlaceFieldName, current.Name != next.Name)
	add(PlaceFieldAliases, !slices.Equal(current.Aliases, next.Aliases))
	add(PlaceFieldCoordinates, moved)
	add(PlaceFieldPrecision, current.Precision != next.Precision)
	add(PlaceFieldPositionNote, current.PositionNote != next.PositionNote)
	add(PlaceFieldLandmark, !reflect.DeepEqual(current.Landmark, next.Landmark))
	add(PlaceFieldCategory, current.Category != next.Category)
	add(PlaceFieldCuisine, !slices.Equal(current.Cuisine, next.Cuisine))
	return changed
}

// storedLandmarkValue returns l as places.landmark stores it; nil for none.
func storedLandmarkValue(l *domain.Landmark) any {
	switch {
	case l == nil:
		return nil
	case l.Type == domain.LandmarkPlace:
		return map[string]any{"type": domain.LandmarkPlace, "place_uuid": l.PlaceUUID}
	default:
		return map[string]any{"type": domain.LandmarkText, "text": l.Text}
	}
}

func handleDeletePlace(e *core.RequestEvent) error {
	id, ok := pathUUID(e, "uuid")
	if !ok {
		return notFound(e)
	}
	var req DeletePlaceRequest
	if err := readJSON(e, &req, maxModerationBody); err != nil {
		return requestError(e, err)
	}
	reason, ok := cleanText(req.Reason, MaxPlaceDeleteReasonLength, true)
	if !ok {
		return invalidField(e, "reason")
	}
	v := ViewerOf(e)
	actor := auth.CurrentMember(e)
	err := e.App.RunInTransaction(func(tx core.App) error {
		if err := checkStillMaintainer(tx, actor); err != nil {
			return err
		}
		place, err := store.VisiblePlaces(tx, v).Where(dbx.HashExp{store.Places + "." + store.FieldUUID: id}).One()
		if err != nil {
			return err
		}
		if err := store.SoftDelete(tx, place); err != nil {
			return err
		}
		return store.WriteAudit(tx, actor, AuditPlaceDelete, store.Places, id, map[string]any{"reason": reason})
	})
	if err != nil {
		return answerEdit(e, err)
	}
	return respond(e, http.StatusOK, DeletedPlace{Place: id})
}

// Editing, revisions and deleting (internal/api/recommendations.go): POST /api/osfm/recommendations/{uuid} (the author
// or a maintainer edits), GET …/revisions (everybody who sees the recommendation), POST …/delete (the author only),
// POST /api/osfm/places/{uuid} (members change a place's fields) and POST /api/osfm/places/{uuid}/delete
// (maintainers). Writes throw WriteError (createApi.ts), so that the forms show the server's field problems; after a
// write the pages invalidate what shows the place (invalidateAfterEdit).

import { queryOptions, type QueryClient } from '@tanstack/react-query'
import {
  type EditPlaceRequest,
  PlaceDeletePath,
  PlaceEditPath,
  type RecommendationInput,
  RecommendationDeletePath,
  RecommendationPath,
  type RecommendationRevisions,
  RecommendationRevisionsPath,
  type Revision,
} from '@/api/types.gen'
import { ApiError, apiJson } from '@/lib/api'
import { field } from '@/lib/authApi'
import { invalidateAfterWrite, post, relative } from '@/create/createApi'
import { parsePlaceCard, type PlaceCard } from '@/place/placeApi'

export type { EditPlaceRequest, Revision }

/** A route's path relative to the API base, with its {uuid} filled in. */
function path(pattern: string, uuid: string): string {
  return relative(pattern).replace('{uuid}', encodeURIComponent(uuid))
}

export const revisionsQueryKey = (rec: string) => ['recommendation', rec, 'revisions'] as const

/** Edits a recommendation: its content (and, for its author, its visibility). The signature is never sent (M2-Q2). */
export async function editRecommendation(rec: string, input: RecommendationInput): Promise<void> {
  await post(path(RecommendationPath, rec), input)
}

/** The author deletes their recommendation: its content is erased and its revisions go with it (M2-Q9). */
export async function deleteRecommendation(rec: string): Promise<void> {
  await post(path(RecommendationDeletePath, rec), {})
}

/** Changes the fields of a place the request carries; returns the card as it is now. */
export async function editPlace(place: string, request: EditPlaceRequest): Promise<PlaceCard> {
  return parsePlaceCard(await post(path(PlaceEditPath, place), request))
}

/** A maintainer deletes a place, with a reason for the audit log (M2-Q4). */
export async function deletePlace(place: string, reason: string): Promise<void> {
  await post(path(PlaceDeletePath, place), { reason })
}

const isString = (value: unknown): value is string => typeof value === 'string'
const isStrings = (value: unknown): value is string[] => Array.isArray(value) && value.every(isString)

function isRevision(value: unknown): value is Revision {
  const content = field(value, 'content')
  return (
    isString(field(value, 'uuid')) &&
    isString(field(value, 'createdAt')) &&
    isString(field(value, 'editorRole')) &&
    isString(field(content, 'attitude')) &&
    isString(field(content, 'text')) &&
    isStrings(field(content, 'dishes')) &&
    isStrings(field(content, 'timeSlots')) &&
    isString(field(content, 'season')) &&
    Array.isArray(field(content, 'sources'))
  )
}

/** Reads the body of GET …/revisions; throws when it does not have the shape of one. */
export function parseRevisions(body: unknown): Revision[] {
  const revisions = field(body, 'revisions')
  if (!Array.isArray(revisions) || !revisions.every(isRevision)) {
    throw new Error(`${RecommendationRevisionsPath}: unexpected response`)
  }
  return (body as RecommendationRevisions).revisions
}

/** The revisions of a recommendation, newest first. A 4xx answer is final. */
export const revisionsQuery = (rec: string) =>
  queryOptions({
    queryKey: revisionsQueryKey(rec),
    queryFn: async ({ signal }) => parseRevisions(await apiJson(path(RecommendationRevisionsPath, rec), { signal })),
    staleTime: 0,
    retry: (failures, error) => !(error instanceof ApiError && error.status < 500) && failures < 2,
  })

/** After an edit or a deletion: what shows the place (invalidateAfterWrite) and the recommendation's revisions. */
export async function invalidateAfterEdit(queryClient: QueryClient, place: string, rec?: string) {
  await Promise.all([
    invalidateAfterWrite(queryClient, place),
    rec ? queryClient.invalidateQueries({ queryKey: revisionsQueryKey(rec) }) : Promise.resolve(),
  ])
}

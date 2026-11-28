// Editing a place's fields (M2-Q4): the form's values from the card, their checks (as a new place's, placeForm.ts) and
// the request, which carries only what changed. A field left out stays as it is on the server; that also keeps a
// landmark the member may not see (the card leaves it out), unless they set another one.

import type { EditPlaceRequest, LandmarkInput } from '@/api/types.gen'
import { categories, cuisines, precisions } from '@/lib/enums'
import type { LandmarkValues, PlaceValues, Point } from '@/create/placeForm'
import { limits, lineProblem, type Problems, textProblem } from '@/create/recommendationForm'
import type { PlaceCard } from '@/place/placeApi'

/** The server's limit of a place's aliases (domain.MaxAliases). */
export const maxAliases = 10

/** The values of the place's form, and its other names one per line. */
export interface PlaceEditValues {
  place: PlaceValues
  aliases: string
}

const isPrecision = (v: string): v is PlaceValues['precision'] => (precisions as readonly string[]).includes(v)
const isCategory = (v: string): v is (typeof categories)[number] => (categories as readonly string[]).includes(v)
const isCuisine = (v: string): v is (typeof cuisines)[number] => (cuisines as readonly string[]).includes(v)

/** The landmark of the card as the form holds it; none when the card shows none. */
function landmarkOf(card: PlaceCard): LandmarkValues {
  if (card.landmark?.type === 'place' && card.landmark.place) {
    return { type: 'place', place: card.landmark.place.uuid }
  }
  if (card.landmark?.type === 'text' && card.landmark.text) {
    return { type: 'text', text: card.landmark.text }
  }
  return { type: 'none' }
}

/** The form's values for the place as its card shows it. */
export function placeEditValuesFrom(card: PlaceCard): PlaceEditValues {
  return {
    place: {
      name: card.name,
      precision: isPrecision(card.precision) ? card.precision : 'exact',
      category: isCategory(card.category) ? card.category : '',
      cuisine: card.cuisine.filter(isCuisine),
      positionNote: card.positionNote,
      landmark: landmarkOf(card),
    },
    aliases: card.aliases.join('\n'),
  }
}

/** The aliases as they are sent: one per line, trimmed, without empty ones and repeats. */
export function aliasList(text: string): string[] {
  return [...new Set(text.split('\n').map((a) => a.trim()))].filter((a) => a !== '')
}

/** The problems of the values, none when they can be sent. */
export function placeEditProblems(values: PlaceEditValues): Problems {
  const { place } = values
  const problems: Problems = {}
  const name = lineProblem(place.name, limits.name, true)
  if (name) {
    problems.name = name
  }
  const aliases = aliasList(values.aliases)
  if (aliases.length > maxAliases) {
    problems.aliases = 'tooMany'
  } else {
    const alias = aliases.map((a) => lineProblem(a, limits.name, false)).find((p) => p !== null)
    if (alias) {
      problems.aliases = alias
    }
  }
  const note = textProblem(place.positionNote, limits.positionNote, false)
  if (note) {
    problems.positionNote = note
  }
  if (place.landmark.type === 'text') {
    const landmark = lineProblem(place.landmark.text, limits.landmark, true)
    if (landmark) {
      problems.landmark = landmark
    }
  } else if (place.landmark.type === 'place' && place.landmark.place === '') {
    problems.landmark = 'required'
  }
  return problems
}

function sameLandmark(a: LandmarkValues, b: LandmarkValues): boolean {
  if (a.type === 'place' && b.type === 'place') {
    return a.place === b.place
  }
  if (a.type === 'text' && b.type === 'text') {
    return a.text.trim() === b.text.trim()
  }
  return a.type === b.type
}

const sameList = (a: readonly string[], b: readonly string[]) => a.length === b.length && a.every((x, i) => x === b[i])

/**
 * The request for the values, which placeEditProblems found nothing wrong with: only the fields that differ from
 * initial, and the point when the member moved it. Empty when nothing changed.
 */
export function toEditPlaceRequest(
  initial: PlaceEditValues,
  values: PlaceEditValues,
  point: Point | null,
): EditPlaceRequest {
  const request: EditPlaceRequest = {}
  const before = initial.place
  const after = values.place
  if (after.name.trim() !== before.name.trim()) {
    request.name = after.name.trim()
  }
  const aliases = aliasList(values.aliases)
  if (!sameList(aliases, aliasList(initial.aliases))) {
    request.aliases = aliases
  }
  if (after.precision !== before.precision) {
    request.precision = after.precision
  }
  if (after.category !== before.category) {
    request.category = after.category
  }
  const cuisine = cuisines.filter((c) => after.cuisine.includes(c))
  if (
    !sameList(
      cuisine,
      cuisines.filter((c) => before.cuisine.includes(c)),
    )
  ) {
    request.cuisine = cuisine
  }
  if (after.positionNote.trim() !== before.positionNote.trim()) {
    request.positionNote = after.positionNote.trim()
  }
  if (!sameLandmark(after.landmark, before.landmark)) {
    let landmark: LandmarkInput = { type: 'none' }
    if (after.landmark.type === 'place') {
      landmark = { type: 'place', place: after.landmark.place }
    } else if (after.landmark.type === 'text') {
      landmark = { type: 'text', text: after.landmark.text.trim() }
    }
    request.landmark = landmark
  }
  if (point) {
    request.lat = point.lat
    request.lon = point.lon
    request.sourceCoord = { crs: 'wgs84', source: point.source }
  }
  return request
}

// The pure parts of editing a recommendation and reading its revisions: how the fixed signature reads on the edit
// form, and the versions of the content from the revisions.

import type { RecommendationView, RevisionContent } from '@/api/types.gen'
import type { Revision } from './editApi'

/** The texts of a fixed signature: the author's, which name it is; anyone else's, the name only. */
export interface SignatureTexts {
  main: (name: string) => string
  pseudonym: (name: string) => string
  left: string
}

/** The fixed signature as the edit form shows it: which name, for the author; the name everybody sees, otherwise. */
export function signatureLabel(rec: RecommendationView, texts: SignatureTexts): string {
  if (rec.isMine && rec.displayAs === 'pseudonym') {
    return texts.pseudonym(rec.displayName)
  }
  if (rec.isMine && rec.displayAs === 'main') {
    return texts.main(rec.displayName)
  }
  return rec.authorLeft ? texts.left : rec.displayName
}

/** One version of the content and how it came to be: written first, or an edit by the author or a maintainer. */
export interface Version {
  key: string
  content: RevisionContent
  current: boolean
  /** null: as first written */
  editorRole: string | null
  at: string
}

/**
 * The versions of rec, newest first, from its revisions (newest first): the current content, made by the newest edit
 * (or written so), then each revision's content, made by the edit before it (or written so, for the oldest).
 */
export function versionsOf(rec: RecommendationView, revisions: Revision[]): Version[] {
  const madeBy = (i: number) => {
    const edit = revisions[i]
    return edit ? { editorRole: edit.editorRole, at: edit.createdAt } : { editorRole: null, at: rec.createdAt }
  }
  const current: RevisionContent = {
    attitude: rec.attitude,
    text: rec.text,
    dishes: rec.dishes,
    timeSlots: rec.timeSlots,
    season: rec.season,
    sources: rec.sources,
    visitedOn: rec.visitedOn,
  }
  return [
    { key: 'current', content: current, current: true, ...madeBy(0) },
    ...revisions.map((r, i) => ({ key: r.uuid, content: r.content, current: false, ...madeBy(i + 1) })),
  ]
}

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { HistoryIcon, PencilIcon, Trash2Icon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'
import { WriteError } from '@/create/createApi'
import { deleteRecommendation, invalidateAfterEdit } from '@/edit/editApi'
import { editRecommendationPath, revisionsPath } from '@/lib/paths'
import { rateLimitMessage } from '@/lib/rateLimit'
import { useSession } from '@/session/useSession'
import type { RecommendationSlotProps } from './types'

/**
 * Edit, delete and revisions of one recommendation (T031; C5, C6):
 *
 * - its author edits it (editRecommendationPath) and deletes it, after an inline confirmation (not a modal dialog);
 * - maintainers edit it too, but never delete it here: deleting a violation is done in the review (H6, M2-Q9);
 * - everybody who sees an edited recommendation can read its revisions (revisionsPath). The card itself links "edited
 *   by a maintainer on …" there.
 */
export function RecommendationActions({ place, recommendation: rec }: RecommendationSlotProps) {
  const { t } = useTranslation('edit')
  const session = useSession()
  if (session.status !== 'signed-in') {
    return null
  }
  const maintainer = session.me.role === 'maintainer'
  const edited = !rec.editedByMaintainerAt && changedSinceCreated(rec.createdAt, rec.updatedAt)
  return (
    <>
      {(rec.isMine || maintainer) && (
        <Button asChild variant="ghost" size="sm">
          <Link to={editRecommendationPath(place.uuid, rec.uuid)}>
            <PencilIcon aria-hidden="true" />
            {t('card.edit')}
          </Link>
        </Button>
      )}
      {rec.isMine && <DeleteRecommendation place={place.uuid} rec={rec.uuid} />}
      {edited && (
        <Button asChild variant="ghost" size="sm">
          <Link to={revisionsPath(place.uuid, rec.uuid)}>
            <HistoryIcon aria-hidden="true" />
            {t('card.history')}
          </Link>
        </Button>
      )}
    </>
  )
}

/**
 * Whether a recommendation changed after it was written (more than a second later: both times are set when it is
 * created). Hiding and showing it change it too; its revisions then say that there are no earlier versions.
 */
function changedSinceCreated(createdAt: string, updatedAt: string): boolean {
  return Date.parse(updatedAt) - Date.parse(createdAt) > 1000
}

/** The author's delete: a button, then what it means and a confirmation in place. */
function DeleteRecommendation({ place, rec }: { place: string; rec: string }) {
  const { t } = useTranslation('edit')
  const queryClient = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const remove = useMutation({
    mutationFn: () => deleteRecommendation(rec),
    onSuccess: async () => {
      setConfirming(false)
      await invalidateAfterEdit(queryClient, place, rec)
    },
  })
  if (!confirming) {
    return (
      <Button
        variant="ghost"
        size="sm"
        onClick={() => {
          remove.reset()
          setConfirming(true)
        }}
      >
        <Trash2Icon aria-hidden="true" />
        {t('card.delete')}
      </Button>
    )
  }
  let error: string | null = null
  if (remove.error instanceof WriteError && remove.error.status === 429) {
    error = rateLimitMessage(remove.error.retryAfter)
  } else if (remove.error) {
    error = t('card.deleteError')
  }
  return (
    <div role="group" aria-label={t('card.delete')} className="flex basis-full flex-col gap-2 rounded-lg border p-3">
      <p>{t('card.deleteConfirm')}</p>
      {error && (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="destructive"
          size="sm"
          disabled={remove.isPending}
          onClick={() => {
            remove.mutate()
          }}
        >
          {t('card.deleteYes')}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            setConfirming(false)
          }}
        >
          {t('card.deleteNo')}
        </Button>
      </div>
    </div>
  )
}

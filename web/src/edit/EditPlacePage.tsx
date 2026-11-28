// Editing a place's fields, /p/:place/edit (M2-Q4): every member who sees the place may change its name, other names,
// precision, category, cuisine, position note, landmark and position, like a shared map. The form is the new place's
// (PlaceFields); the position is moved with the same crosshair (PinStep), and is never shown as numbers (H3). Only
// what changed is sent. Who changed a place is recorded for maintainers only; the place itself names nobody.
// Maintainers may also delete the place, with a reason (an inline confirmation, not a modal dialog).

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { MapPinIcon, MoveIcon, Trash2Icon } from 'lucide-react'
import { lazy, Suspense, type SyntheticEvent, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { CodeLandmarkCycle, MaxPlaceDeleteReasonLength } from '@/api/types.gen'
import { InvalidLinkPage } from '@/components/ComingSoon'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { TextAreaField } from '@/create/controls'
import { invalidateAfterWrite, WriteError } from '@/create/createApi'
import { FormMessage, OfflineNotice } from '@/create/FormMessage'
import { focusFirstProblem, useOnline, useProblemText } from '@/create/formUtils'
import type { PinView } from '@/create/PinStep'
import type { Point } from '@/create/placeForm'
import { PlaceFields } from '@/create/PlaceFields'
import { SaveBar } from '@/create/RecommendationFields'
import { limits, type Problems, serverProblems } from '@/create/recommendationForm'
import { useMapSearch } from '@/filters/useFilters'
import { usePlaceParams } from '@/lib/paths'
import { rateLimitMessage } from '@/lib/rateLimit'
import { type PlaceCard, placeCardQueryKey } from '@/place/placeApi'
import { useSession } from '@/session/useSession'
import { EditFrame, WithCard } from './common'
import { useBackToCard } from './useBackToCard'
import { deletePlace, editPlace, invalidateAfterEdit } from './editApi'
import {
  maxAliases,
  type PlaceEditValues,
  placeEditProblems,
  placeEditValuesFrom,
  toEditPlaceRequest,
} from './placeEdit'

const PinStep = lazy(() => import('@/create/PinStep'))

export function EditPlacePage() {
  const { t } = useTranslation('edit')
  const params = usePlaceParams()
  if (!params) {
    return <InvalidLinkPage />
  }
  return (
    <EditFrame title={t('place.title')}>
      <WithCard place={params.place}>{(card) => <PlaceEditor card={card} />}</WithCard>
    </EditFrame>
  )
}

/** The problems of the server's answer, by field; a landmark cycle is about the landmark. */
function answerProblems(error: unknown): Problems | null {
  if (error instanceof WriteError && error.code === CodeLandmarkCycle) {
    return { landmark: 'invalid' }
  }
  return serverProblems(error)
}

function PlaceEditor({ card }: { card: PlaceCard }) {
  const { t } = useTranslation(['edit', 'create'])
  const queryClient = useQueryClient()
  const online = useOnline()
  const back = useBackToCard()
  const session = useSession()
  const problemText = useProblemText()
  const formRef = useRef<HTMLFormElement>(null)
  const [initial] = useState(() => placeEditValuesFrom(card))
  const [values, setValues] = useState<PlaceEditValues>(initial)
  const [problems, setProblems] = useState<Problems>({})
  // The new position, once the member moved the crosshair; null keeps the place where it is.
  const [moved, setMoved] = useState<Point | null>(null)
  const [pinOpen, setPinOpen] = useState(false)
  const point: Point = moved ?? { lat: card.lat, lon: card.lon, source: 'crosshair' }
  const maintainer = session.status === 'signed-in' && session.me.role === 'maintainer'

  const save = useMutation({
    mutationFn: async () => {
      const request = toEditPlaceRequest(initial, values, moved)
      if (Object.keys(request).length > 0) {
        await editPlace(card.uuid, request)
      }
    },
    onSuccess: async () => {
      await invalidateAfterEdit(queryClient, card.uuid)
      back(card)
    },
    onError: () => {
      focusFirstProblem(formRef.current)
    },
  })
  const shown = { ...(answerProblems(save.error) ?? {}), ...problems }

  const submit = (e: SyntheticEvent) => {
    e.preventDefault()
    const found = placeEditProblems(values)
    setProblems(found)
    if (Object.keys(found).length > 0) {
      focusFirstProblem(formRef.current)
      return
    }
    save.mutate()
  }

  if (pinOpen) {
    const start: PinView = { city: card.city, center: [point.lon, point.lat], zoom: 17, point }
    return (
      <div className="-mx-4 h-[calc(100dvh-10.5rem-2px-env(safe-area-inset-top)-env(safe-area-inset-bottom))]">
        <Suspense
          fallback={
            <div role="status" className="flex h-full items-center justify-center text-sm">
              {t('create:pin.loading')}
            </div>
          }
        >
          <PinStep
            start={start}
            onConfirm={(view) => {
              setMoved(view.point)
              setPinOpen(false)
            }}
          />
        </Suspense>
      </div>
    )
  }

  return (
    <>
      <form ref={formRef} onSubmit={submit} noValidate className="flex flex-col gap-6">
        <OfflineNotice />
        <div className="flex items-center justify-between gap-2 rounded-lg bg-muted px-3 py-2 text-sm">
          <span className="flex items-center gap-2">
            <MapPinIcon aria-hidden="true" className="size-4 shrink-0" />
            {moved ? t('place.positionMoved') : t('place.positionKept')}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => {
              setPinOpen(true)
            }}
          >
            <MoveIcon aria-hidden="true" />
            {t('place.move')}
          </Button>
        </div>
        <PlaceFields
          value={values.place}
          onChange={(place) => {
            setValues({ ...values, place })
          }}
          problems={shown}
          point={point}
          self={card.uuid}
          editing
        />
        <TextAreaField
          label={t('place.aliases')}
          hint={t('place.aliasesHint', { max: maxAliases })}
          value={values.aliases}
          onChange={(aliases) => {
            setValues({ ...values, aliases })
          }}
          problem={problemText(shown.aliases, shown.aliases === 'tooMany' ? maxAliases : limits.name)}
        />
        {save.error instanceof WriteError && save.error.code === CodeLandmarkCycle && (
          <p role="alert" className="text-sm text-destructive">
            {t('place.landmarkCycle')}
          </p>
        )}
        <SaveBar>
          <FormMessage problems={shown} error={save.error} />
          <Button type="submit" size="lg" className="h-12 w-full text-base" disabled={save.isPending || !online}>
            {save.isPending ? t('create:saving') : t('place.save')}
          </Button>
        </SaveBar>
      </form>
      {maintainer && <DeletePlace card={card} />}
    </>
  )
}

/** A maintainer deletes the place: the reason is required and goes to the audit log (M2-Q4). */
function DeletePlace({ card }: { card: PlaceCard }) {
  const { t } = useTranslation('edit')
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const mapSearch = useMapSearch()
  const reasonId = useId()
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const remove = useMutation({
    mutationFn: () => deletePlace(card.uuid, reason.trim()),
    onSuccess: async () => {
      queryClient.removeQueries({ queryKey: placeCardQueryKey(card.uuid) })
      await invalidateAfterWrite(queryClient, card.uuid)
      void navigate({ pathname: '/', search: mapSearch }, { replace: true })
    },
  })
  let error: string | null = null
  if (remove.error instanceof WriteError) {
    error =
      remove.error.status === 429
        ? rateLimitMessage(remove.error.retryAfter)
        : remove.error.status === 404
          ? t('place.delete.notFound')
          : t('place.delete.error')
  } else if (remove.error) {
    error = t('place.delete.error')
  }

  return (
    <section aria-labelledby={`${reasonId}-title`} className="mt-4 flex flex-col gap-3 rounded-lg border p-3">
      <h2 id={`${reasonId}-title`} className="text-base font-medium">
        {t('place.delete.title')}
      </h2>
      <p className="text-sm text-muted-foreground">{t('place.delete.explanation')}</p>
      {!open ? (
        <Button
          type="button"
          variant="outline"
          className="self-start"
          onClick={() => {
            setOpen(true)
          }}
        >
          <Trash2Icon aria-hidden="true" />
          {t('place.delete.action')}
        </Button>
      ) : (
        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (reason.trim() !== '') {
              remove.mutate()
            }
          }}
        >
          <label htmlFor={reasonId} className="text-sm font-medium">
            {t('place.delete.reason')}
          </label>
          <Textarea
            id={reasonId}
            value={reason}
            maxLength={MaxPlaceDeleteReasonLength}
            onChange={(e) => {
              setReason(e.target.value)
            }}
          />
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="destructive" disabled={reason.trim() === '' || remove.isPending}>
              {t('place.delete.confirm')}
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setOpen(false)
              }}
            >
              {t('place.delete.cancel')}
            </Button>
          </div>
        </form>
      )}
    </section>
  )
}

// A recommendation's revisions, /p/:place/r/:rec/history (C5): every version of its content, the newest first, each
// with when it was written and whether by its author or a maintainer. Never who edited, nor how it is signed or who
// may see it: the server sends only the role (privacy invariants 2, 5). The current version is the recommendation as
// the card shows it; each revision holds the content before one edit, so a version's label is the edit that made it.

import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { InvalidLinkPage } from '@/components/ComingSoon'
import { AttitudeBadge } from '@/components/AttitudeBadge'
import { SignatureName } from '@/components/SignatureName'
import { TimeSlotChips } from '@/components/TimeSlotChips'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { usePlaceParams } from '@/lib/paths'
import { formatDay, isAttitude } from '@/place/format'
import { Sources } from '@/place/PlaceCard'
import type { PlaceCard } from '@/place/placeApi'
import { EditFrame, EditMessage, WithCard } from './common'
import { revisionsQuery } from './editApi'
import { type Version, versionsOf } from './recommendationEdit'

export function RevisionsPage() {
  const { t } = useTranslation('edit')
  const params = usePlaceParams()
  if (!params?.rec) {
    return <InvalidLinkPage />
  }
  const rec = params.rec
  return (
    <EditFrame title={t('history.title')}>
      <WithCard place={params.place}>{(card) => <History card={card} uuid={rec} />}</WithCard>
    </EditFrame>
  )
}

/** A moment as date and time in the member's language: several edits can be on one day. */
function formatMoment(moment: string, language: string): string {
  const date = new Date(moment)
  if (Number.isNaN(date.getTime())) {
    return moment
  }
  return new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }).format(date)
}

function History({ card, uuid }: { card: PlaceCard; uuid: string }) {
  const { t } = useTranslation(['edit', 'common', 'place'])
  const rec = card.recommendations.find((r) => r.uuid === uuid)
  const revisions = useQuery({ ...revisionsQuery(uuid), enabled: rec !== undefined })
  if (!rec) {
    return <EditMessage place={card.uuid}>{t('recommendation.notFound')}</EditMessage>
  }
  let body
  if (revisions.isPending) {
    body = (
      <p role="status" className="text-muted-foreground">
        {t('common:app.loading')}
      </p>
    )
  } else if (revisions.isError) {
    body = (
      <div role="alert" className="flex flex-col items-start gap-3">
        <p>{t('history.loadError')}</p>
        <Button
          variant="outline"
          onClick={() => {
            void revisions.refetch()
          }}
        >
          {t('common:retry')}
        </Button>
      </div>
    )
  } else {
    const versions = versionsOf(rec, revisions.data)
    body = (
      <>
        {versions.length === 1 && <p className="text-sm text-muted-foreground">{t('history.none')}</p>}
        <ol aria-label={t('history.versions')} className="flex flex-col gap-3">
          {versions.map((v) => (
            <VersionItem key={v.key} version={v} />
          ))}
        </ol>
      </>
    )
  }
  return (
    <>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="font-medium break-words">{card.name}</span>
        <span aria-hidden="true">·</span>
        <SignatureName name={rec.authorLeft ? t('place:authorLeft') : rec.displayName} />
      </div>
      <p className="text-sm text-muted-foreground">{t('history.explanation')}</p>
      {body}
    </>
  )
}

function VersionItem({ version: v }: { version: Version }) {
  const { t, i18n } = useTranslation(['edit', 'place'])
  const at = formatMoment(v.at, i18n.language)
  const how =
    v.editorRole === null
      ? t('history.written', { date: at })
      : v.editorRole === 'maintainer'
        ? t('history.byMaintainer', { date: at })
        : t('history.byAuthor', { date: at })
  const c = v.content
  return (
    <li className="flex flex-col gap-2 rounded-lg border p-3 text-sm" data-current={v.current ? 'true' : undefined}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        {v.current && <Badge>{t('history.current')}</Badge>}
        <span className="text-muted-foreground">{how}</span>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {isAttitude(c.attitude) && <AttitudeBadge attitude={c.attitude} />}
        <TimeSlotChips slots={c.timeSlots} label={t('place:timeSlots')} />
      </div>
      {c.season !== '' && <p className="break-words">{t('place:season', { season: c.season })}</p>}
      {c.dishes.length > 0 && (
        <div className="flex flex-wrap items-center gap-1">
          <span className="text-muted-foreground">{t('place:dishes')}</span>
          <ul aria-label={t('place:dishes')} className="contents">
            {c.dishes.map((dish, i) => (
              <li key={i}>
                <Badge variant="secondary" className="h-auto whitespace-normal break-words">
                  {dish}
                </Badge>
              </li>
            ))}
          </ul>
        </div>
      )}
      <p className="break-words whitespace-pre-line">{c.text}</p>
      <Sources sources={c.sources} />
      {c.visitedOn && (
        <p className="text-muted-foreground">{t('place:visitedOn', { date: formatDay(c.visitedOn, i18n.language) })}</p>
      )}
    </li>
  )
}

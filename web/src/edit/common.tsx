// What the edit pages share: the place's card loaded with its states (loading, missing, failed) and the page frame.

import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { PageHeading } from '@/components/PageHeading'
import { Button } from '@/components/ui/button'
import { placePath } from '@/lib/paths'
import { isPlaceNotFound, type PlaceCard, placeCardQuery } from '@/place/placeApi'

/** A page of the edit flow: the heading, then the content, as wide as the create forms. */
export function EditFrame({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="mx-auto flex max-w-lg flex-col">
      <PageHeading>{title}</PageHeading>
      <div className="flex flex-col gap-4 px-4 pb-4">{children}</div>
    </div>
  )
}

/** A short message in place of the page's content (not found, not allowed). */
export function EditMessage({ children, place }: { children: ReactNode; place?: string }) {
  const { t } = useTranslation('edit')
  return (
    <div role="alert" className="flex flex-col items-start gap-3">
      <p className="text-muted-foreground">{children}</p>
      {place && (
        <Link to={placePath(place)} className="text-sm text-primary underline underline-offset-2">
          {t('backToPlace')}
        </Link>
      )}
    </div>
  )
}

/** Loads the card of place and renders children with it; says so while loading, when missing and when it failed. */
export function WithCard({ place, children }: { place: string; children: (card: PlaceCard) => ReactNode }) {
  const { t } = useTranslation(['edit', 'common'])
  const card = useQuery(placeCardQuery(place))
  if (card.isPending) {
    return (
      <p role="status" className="text-muted-foreground">
        {t('common:app.loading')}
      </p>
    )
  }
  if (card.isError) {
    return isPlaceNotFound(card.error) ? (
      <EditMessage>{t('placeNotFound')}</EditMessage>
    ) : (
      <div role="alert" className="flex flex-col items-start gap-3">
        <p>{t('loadError')}</p>
        <Button
          variant="outline"
          onClick={() => {
            void card.refetch()
          }}
        >
          {t('common:retry')}
        </Button>
      </div>
    )
  }
  return <>{children(card.data)}</>
}

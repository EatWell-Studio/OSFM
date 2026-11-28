// Editing a recommendation, /p/:place/r/:rec/edit (C5, M2-Q2): the recommendation form of T030 with the
// recommendation's content. Its author and maintainers may edit it. The signature is fixed once created: the author
// sees which of their names it is signed with, a maintainer only the name everybody sees (which one it is is not
// theirs to know here, M2-Q7). Only the author changes the visibility. Every edit is kept in the recommendation's
// revisions; a maintainer's edit is marked on the card and its author is told. Saving opens the place's card.

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { InvalidLinkPage } from '@/components/ComingSoon'
import type { RecommendationInput } from '@/api/types.gen'
import { OfflineNotice } from '@/create/FormMessage'
import { useOnline } from '@/create/formUtils'
import { RecommendationForm } from '@/create/RecommendationFields'
import { recommendationValuesFrom } from '@/create/recommendationForm'
import { usePlaceParams } from '@/lib/paths'
import type { PlaceCard } from '@/place/placeApi'
import { useSession } from '@/session/useSession'
import { EditFrame, EditMessage, WithCard } from './common'
import { useBackToCard } from './useBackToCard'
import { editRecommendation, invalidateAfterEdit } from './editApi'
import { signatureLabel } from './recommendationEdit'

export function EditRecommendationPage() {
  const { t } = useTranslation('edit')
  const params = usePlaceParams()
  if (!params?.rec) {
    return <InvalidLinkPage />
  }
  const rec = params.rec
  return (
    <EditFrame title={t('recommendation.title')}>
      <WithCard place={params.place}>{(card) => <Edit card={card} uuid={rec} />}</WithCard>
    </EditFrame>
  )
}

function Edit({ card, uuid }: { card: PlaceCard; uuid: string }) {
  const { t } = useTranslation(['edit', 'create', 'place'])
  const session = useSession()
  const queryClient = useQueryClient()
  const online = useOnline()
  const back = useBackToCard()
  const rec = card.recommendations.find((r) => r.uuid === uuid)
  const maintainer = session.status === 'signed-in' && session.me.role === 'maintainer'

  const save = useMutation({
    mutationFn: (input: RecommendationInput) => editRecommendation(uuid, input),
    onSuccess: async () => {
      await invalidateAfterEdit(queryClient, card.uuid, uuid)
      back(card)
    },
  })

  if (!rec) {
    return <EditMessage place={card.uuid}>{t('recommendation.notFound')}</EditMessage>
  }
  if (!rec.isMine && !maintainer) {
    return <EditMessage place={card.uuid}>{t('recommendation.notAllowed')}</EditMessage>
  }
  return (
    <>
      <p className="text-base font-medium break-words">{card.name}</p>
      {!rec.isMine && (
        <p role="note" className="rounded-lg bg-muted px-3 py-2 text-sm">
          {t('recommendation.asMaintainer')}
        </p>
      )}
      <OfflineNotice />
      <RecommendationForm
        initial={recommendationValuesFrom(rec)}
        onSubmit={(input) => {
          save.mutate(input)
        }}
        saving={save.isPending}
        error={save.error}
        submitLabel={t('recommendation.save')}
        fixedSignature={signatureLabel(rec, {
          main: (name) => t('create:recommendation.signedMain', { name }),
          pseudonym: (name) => t('create:recommendation.signedPseudonym', { name }),
          left: t('place:authorLeft'),
        })}
        visibilityEditable={rec.isMine}
        canSave={online}
      />
    </>
  )
}

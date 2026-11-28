import { PencilIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'
import { editPlacePath } from '@/lib/paths'
import type { PlaceSlotProps } from './types'

/**
 * "Edit the place" (T031, M2-Q4): every member who sees a place may change its fields, at editPlacePath; maintainers
 * also delete it there.
 */
export function EditPlace({ place }: PlaceSlotProps) {
  const { t } = useTranslation('edit')
  return (
    <Button asChild variant="ghost" size="sm" className="self-start">
      <Link to={editPlacePath(place.uuid)}>
        <PencilIcon aria-hidden="true" />
        {t('card.editPlace')}
      </Link>
    </Button>
  )
}

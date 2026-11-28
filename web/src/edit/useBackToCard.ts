import { useNavigate } from 'react-router'
import { useMapSearch } from '@/filters/useFilters'
import { placePath } from '@/lib/paths'
import { cityParam } from '@/map/rememberedCity'
import type { PlaceCard } from '@/place/placeApi'

/** Opens the card of the place on the map of its city, with the map's filters (T028, T029), replacing this page. */
export function useBackToCard(): (card: PlaceCard) => void {
  const navigate = useNavigate()
  const mapSearch = useMapSearch()
  return (card) => {
    const params = new URLSearchParams(mapSearch)
    if (card.city !== '') {
      params.set(cityParam, card.city)
    }
    void navigate({ pathname: placePath(card.uuid), search: `?${params.toString()}` }, { replace: true })
  }
}

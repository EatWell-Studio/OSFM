// Leaving the circle (D9; internal/api/leave.go): POST /api/osfm/me/leave with what happens to the member's
// recommendations. It needs a recent re-verification (reauth_required otherwise); the last maintainer gets
// last_maintainer. On success the server has ended every session of the member and cleared this device's cookie.

import { CodeLastMaintainer, LeaveDelete, LeaveKeep, type LeftCircle, LeavePath } from '@/api/types.gen'
import { field, postAuth, unexpected } from '@/lib/authApi'

export type LeaveChoice = typeof LeaveDelete | typeof LeaveKeep

export { CodeLastMaintainer, LeaveDelete, LeaveKeep }

const path = LeavePath.replace(/^\/api\/osfm/, '')

/** Leaves the circle, keeping or deleting the recommendations, and returns what the server did. */
export async function leaveCircle(recommendations: LeaveChoice): Promise<LeftCircle> {
  const body = await postAuth(path, { recommendations })
  const choice = field(body, 'recommendations')
  const deleted = field(body, 'deletedRecommendations')
  if ((choice !== LeaveDelete && choice !== LeaveKeep) || typeof deleted !== 'number') {
    throw unexpected(path)
  }
  return { recommendations: choice, deletedRecommendations: deleted }
}

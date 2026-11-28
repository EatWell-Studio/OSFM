import { useMutation, useQuery } from '@tanstack/react-query'
import { Download, LogOut } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { credentialsQueryKey, errorCode, errorRetryAfter, fetchCredentials } from '@/credentials/api'
import { useStepUp } from '@/credentials/useStepUp'
import { rateLimitedCode } from '@/lib/authApi'
import { rateLimitMessage } from '@/lib/rateLimit'
import { useForgetSession } from '@/session/useLogout'
import { useSession } from '@/session/useSession'
import { CodeLastMaintainer, LeaveDelete, LeaveKeep, type LeaveChoice, leaveCircle } from './leaveApi'
import { downloadPersonalExport, PersonalExportError } from './personalExportApi'

const choices = [
  { value: LeaveKeep, label: 'keep', hint: 'keepHint' },
  { value: LeaveDelete, label: 'delete', hint: 'deleteHint' },
] as const satisfies readonly { value: LeaveChoice; label: string; hint: string }[]

/**
 * Leaving the circle, at the end of the "me" page (D9, M2-Q10): what leaving does and what each choice does to the
 * member's recommendations, a download of the personal export first (E6: afterwards there is no way to get it), then
 * an inline confirmation and, when the session was not verified recently, the re-verification panel. Once the server
 * has let the member go, the app forgets everything it fetched, as on signing out, and goes to the sign-in page.
 */
export function LeaveSection() {
  const { t } = useTranslation('leave')
  const headingId = useId()
  const name = useId()
  const session = useSession()
  const credentials = useQuery({ queryKey: credentialsQueryKey, queryFn: fetchCredentials })
  const stepUp = useStepUp(credentials.data)
  const forget = useForgetSession()
  const [choice, setChoice] = useState<LeaveChoice | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [exporting, setExporting] = useState(false)
  const [exportError, setExportError] = useState<string | null>(null)

  const leave = useMutation({
    mutationFn: leaveCircle,
    onSuccess: () => forget({ left: true }),
    onError: (err) => {
      if (stepUp.handleError(err)) {
        return
      }
      switch (errorCode(err)) {
        case CodeLastMaintainer:
          setError(t('errors.lastMaintainer'))
          break
        case rateLimitedCode:
          setError(rateLimitMessage(errorRetryAfter(err)))
          break
        default:
          setError(t('errors.generic'))
      }
    },
  })

  const download = async () => {
    setExporting(true)
    setExportError(null)
    try {
      await downloadPersonalExport()
    } catch (e) {
      setExportError(
        e instanceof PersonalExportError && e.status === 429 ? rateLimitMessage(e.retryAfter) : t('exportError'),
      )
    } finally {
      setExporting(false)
    }
  }

  const maintainer = session.status === 'signed-in' && session.me.role === 'maintainer'

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-3 rounded-lg border border-destructive/40 p-3">
      <h2 id={headingId} className="text-lg font-medium">
        {t('title')}
      </h2>
      <p className="text-sm">{t('intro')}</p>
      <p className="text-sm text-muted-foreground">{t('also')}</p>
      <p className="text-sm font-medium">{t('exportFirst')}</p>
      <div>
        <Button
          variant="outline"
          disabled={exporting}
          onClick={() => {
            void download()
          }}
        >
          <Download aria-hidden="true" />
          {exporting ? t('exporting') : t('export')}
        </Button>
      </div>
      {exportError !== null && (
        <p role="alert" className="text-sm text-destructive">
          {exportError}
        </p>
      )}
      <fieldset className="flex flex-col gap-2" disabled={leave.isPending}>
        <legend className="text-sm font-medium">{t('recommendations')}</legend>
        {choices.map(({ value, label, hint }) => (
          <label key={value} className="flex items-start gap-2 text-sm">
            <input
              type="radio"
              name={name}
              value={value}
              checked={choice === value}
              onChange={() => {
                setChoice(value)
                setConfirming(false)
                setError(null)
              }}
              className="mt-1"
            />
            <span>
              {t(label)}
              <span className="block text-muted-foreground">{t(hint)}</span>
            </span>
          </label>
        ))}
      </fieldset>
      {maintainer && <p className="text-sm text-muted-foreground">{t('maintainerNote')}</p>}
      {stepUp.panel}
      {confirming && choice !== null ? (
        <div className="flex flex-col gap-2">
          <p className="text-sm font-medium">{t(choice === LeaveDelete ? 'confirmDelete' : 'confirmKeep')}</p>
          <div className="flex flex-wrap gap-2">
            <Button
              variant="destructive"
              disabled={leave.isPending}
              onClick={() => {
                setError(null)
                stepUp.guard(() => {
                  leave.mutate(choice)
                })
              }}
            >
              <LogOut aria-hidden="true" />
              {leave.isPending ? t('leaving') : t('confirm')}
            </Button>
            <Button
              variant="ghost"
              disabled={leave.isPending}
              onClick={() => {
                setConfirming(false)
                setError(null)
              }}
            >
              {t('cancel')}
            </Button>
          </div>
        </div>
      ) : (
        <div>
          <Button
            variant="outline"
            disabled={choice === null}
            onClick={() => {
              setError(null)
              setConfirming(true)
            }}
          >
            {t('start')}
          </Button>
        </div>
      )}
      {error !== null && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </section>
  )
}

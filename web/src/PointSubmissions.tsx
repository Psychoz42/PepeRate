import { useState } from 'react'
import type { SessionUser } from './AccountMenu'
import { PointEditor } from './PointEditor'
import { pointKindLabels } from './PointCard'
import { ProfileDialog } from './PlayerProfiles'
import {
  queueUrl, sendPointRequest, submissionsUrl,
  type EditSnapshot, type PointBlock, type PointWorld, type Submission, type SubmissionResult, type SubmissionSummary,
} from './pointSubmissionApi'
import { siteUrl } from './siteUrl'
import { useApi } from './useApi'
import './point-submissions.css'

export type PointMenuView = 'create' | 'mine' | 'adminCreate' | 'moderation'
export type PointView = { mode: PointMenuView } | { mode: 'edit'; pointId: string; snapshot: EditSnapshot }

const viewTitles = {
  create: 'Предложить место',
  adminCreate: 'Создать точку',
  edit: 'Предложить изменения',
  mine: 'Мои заявки',
  moderation: 'Модерация точек',
}
const statusNames = { pending: 'На модерации', approved: 'Одобрена', rejected: 'Отклонена' }
const dateFormat = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'short' })

export function PointSubmissions({ initialView, user, worldId, worlds, block, onClose, onPublished }: {
  initialView: PointView
  user: SessionUser
  worldId: string
  worlds: PointWorld[]
  block?: PointBlock
  onClose: () => void
  onPublished: () => void
}) {
  const [view, setView] = useState(initialView)
  const [completed, setCompleted] = useState<SubmissionResult>()
  const [openedId, setOpenedId] = useState<string>()
  const moderation = view.mode === 'moderation'
  const listing = moderation || view.mode === 'mine'
  const title = completed
    ? completed.status === 'approved' ? 'Точка опубликована' : 'Заявка отправлена'
    : openedId ? 'Просмотр заявки' : viewTitles[view.mode]

  return (
    <ProfileDialog title={title} onClose={onClose} className="point-dialog">
      {completed ? (
        <div className="point-submission-feedback">
          <p role="status">{completed.status === 'approved'
            ? 'Карточка доступна на карте соответствующего мира.'
            : 'Статус и решение модератора появятся в разделе «Мои заявки».'}</p>
          <div className="profile-actions">
            {completed.status !== 'approved' && <button className="profile-button" type="button" onClick={() => {
              setView({ mode: 'mine' }); setCompleted(undefined)
            }}>К моим заявкам</button>}
            <button className="profile-button profile-button--quiet" type="button" onClick={onClose}>К карте</button>
          </div>
        </div>
      ) : listing ? (
        openedId ? <SubmissionReview id={openedId} worlds={worlds} moderation={moderation} onBack={() => setOpenedId(undefined)}
          onPublished={onPublished} />
          : <SubmissionList moderation={moderation} worlds={worlds} onOpen={setOpenedId} />
      ) : (
        <PointEditor user={user} worlds={worlds} worldId={worldId} block={block}
          current={view.mode === 'edit' ? { pointId: view.pointId, snapshot: view.snapshot } : undefined}
          direct={view.mode === 'adminCreate'} onComplete={(result) => {
            if (result.status === 'approved') onPublished()
            setCompleted(result)
          }} />
      )}
    </ProfileDialog>
  )
}

function SubmissionList({ moderation, worlds, onOpen }: {
  moderation: boolean
  worlds: PointWorld[]
  onOpen: (id: string) => void
}) {
  const { state, retry } = useApi<{ submissions: SubmissionSummary[] }>(moderation ? queueUrl : submissionsUrl)
  if (state.status === 'loading') return <p role="status">Загружаем заявки…</p>
  if (state.status === 'error') return <SubmissionRetry onRetry={retry} />
  if (!state.data.submissions.length) {
    return <p role="status">{moderation ? 'В очереди пока нет заявок.' : 'У вас пока нет заявок.'}</p>
  }
  return (
    <ul className="point-queue">
      {state.data.submissions.map((submission) => (
        <li key={submission.id}>
          <button type="button" onClick={() => onOpen(submission.id)}>
            <strong>{submission.name}</strong>
            <span>
              {worlds.find((world) => world.id === submission.worldId)?.name}
              {' · '}{submission.isEdit ? 'Изменение места' : 'Новое место'}
              {moderation ? ` · @${submission.submittedBy}` : ` · ${statusNames[submission.status]}`}
            </span>
            <time dateTime={submission.submittedAt}>{dateFormat.format(new Date(submission.submittedAt))}</time>
          </button>
        </li>
      ))}
    </ul>
  )
}

function SubmissionReview({ id, worlds, moderation, onBack, onPublished }: {
  id: string
  worlds: PointWorld[]
  moderation: boolean
  onBack: () => void
  onPublished: () => void
}) {
  const { state, retry } = useApi<Submission>(`${submissionsUrl}/${encodeURIComponent(id)}`)
  const [result, setResult] = useState<SubmissionResult>()
  const [reason, setReason] = useState('')
  const [showReject, setShowReject] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const submission = state.status === 'loaded' ? state.data : undefined
  const status = result?.status ?? submission?.status

  async function decide(decision: 'approve' | 'reject') {
    setSaving(true)
    setError('')
    try {
      const saved = await sendPointRequest(`${queueUrl}/${encodeURIComponent(id)}/decision`, {
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ decision, reason: decision === 'reject' ? reason : '' }),
      })
      if (saved.status === 'approved') onPublished()
      setResult(saved)
    } catch (error) {
      setError(error instanceof Error ? error.message : 'Не удалось сохранить решение.')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="point-review">
      <button className="profile-button profile-button--quiet" type="button" disabled={saving} onClick={onBack}>
        {moderation ? 'К очереди' : 'К моим заявкам'}
      </button>
      {state.status === 'loading' && <p role="status">Загружаем заявку…</p>}
      {state.status === 'error' && <SubmissionRetry onRetry={retry} />}
      {submission && status && (
        <>
          <div className="point-submission-meta">
            <h3>{submission.name}</h3>
            <p>{submission.isEdit ? 'Изменение места' : 'Новое место'} · {statusNames[status]}</p>
            <p>{worlds.find((world) => world.id === submission.worldId)?.name} · X {submission.x} · Z {submission.z}</p>
            <p>{pointKindLabels[submission.kind]} · Заявка от @{submission.submittedBy}</p>
          </div>
          {submission.description && <p className="point-submission-description">{submission.description}</p>}
          {submission.authors.length > 0 && (
            <section aria-label="Авторы">
              <h4>Авторы</h4>
              <ul className="point-author-list">
                {submission.authors.map((author, index) => (
                  <li key={author.discordId ?? index}>
                    <span>{author.name} {author.discordUsername && <small>@{author.discordUsername}</small>}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}
          {submission.photos.length > 0 && (
            <section aria-label="Фотографии">
              <h4>Фотографии</h4>
              <div className="point-review-photos">
                {submission.photos.map((photo) => (
                  <figure key={photo.position}>
                    <a href={siteUrl(photo.url)} target="_blank" rel="noreferrer" aria-label={photo.alt}>
                      <img src={siteUrl(photo.url)} alt={photo.alt} loading="lazy" />
                    </a>
                    {photo.caption && <figcaption>{photo.caption}</figcaption>}
                  </figure>
                ))}
              </div>
            </section>
          )}
          {status === 'rejected' && (result ? reason.trim() : submission.rejectionReason) && (
            <div className="point-submission-meta">
              <h4>Причина отклонения</h4>
              <p>{result ? reason.trim() : submission.rejectionReason}</p>
            </div>
          )}
          {result && <p role="status">{status === 'approved' ? 'Карточка опубликована.' : 'Решение сохранено.'}</p>}
          {moderation && status === 'pending' && (
            <div className="point-decision">
              {showReject && <label>Причина отказа (необязательно)
                <textarea maxLength={500} rows={3} value={reason} disabled={saving}
                  onChange={(event) => setReason(event.target.value)} />
              </label>}
              {error && <p className="profile-error" role="alert">{error}</p>}
              <div className="profile-actions">
                {showReject ? (
                  <>
                    <button className="profile-button" type="button" disabled={saving} onClick={() => { void decide('reject') }}>
                      Подтвердить отказ
                    </button>
                    <button className="profile-button profile-button--quiet" type="button" disabled={saving}
                      onClick={() => setShowReject(false)}>Отмена</button>
                  </>
                ) : (
                  <>
                    <button className="profile-button" type="button" disabled={saving} onClick={() => { void decide('approve') }}>
                      Одобрить и опубликовать
                    </button>
                    <button className="profile-button profile-button--quiet" type="button" disabled={saving}
                      onClick={() => { setError(''); setShowReject(true) }}>Отклонить</button>
                  </>
                )}
              </div>
            </div>
          )}
        </>
      )}
    </div>
  )
}

function SubmissionRetry({ onRetry }: { onRetry: () => void }) {
  return (
    <div className="profile-retry">
      <p role="alert">Не удалось загрузить данные заявки.</p>
      <button type="button" className="profile-button" onClick={onRetry}>Повторить</button>
    </div>
  )
}

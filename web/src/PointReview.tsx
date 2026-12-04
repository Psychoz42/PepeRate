import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import type { Session } from './AccountMenu'
import {
  discordLoginUrl, newReviewRequestId, pointReviewUrl, postReview, reviewBodyLimit, ReviewRequestError, type Review,
} from './reviewApi'
import { clearReviewDraft, saveReviewDraft, type ReviewDraft } from './reviewDraft'
import { useApi } from './useApi'
import './reviews.css'

const ratings = [1, 2, 3, 4, 5]
const states = {
  pending: 'Отзыв на модерации.',
  published: 'Отзыв опубликован.',
  rejected: 'Отзыв отклонён.',
}

type Props = {
  pointId: string
  worldId: string
  session: Session | null
  initialDraft?: ReviewDraft
  onComplete: (published: boolean) => void
}

export function ReviewStars({ rating }: { rating: number }) {
  return (
    <span className="review-stars" role="img" aria-label={`${rating} из 5`}>
      <span aria-hidden="true">{'★'.repeat(rating)}</span>
      <span className="review-unfilled" aria-hidden="true">{'☆'.repeat(5 - rating)}</span>
    </span>
  )
}

export function PointReview(props: Props) {
  const { session } = props
  if (!session) return <p className="empty-state" role="status">Проверяем вход…</p>
  return session.user
    ? <MemberReview key={session.user.discordId} {...props} />
    : <ReviewForm {...props} existing={null} />
}

function MemberReview(props: Props) {
  const { state, retry } = useApi<{ review: Review | null }>(`${pointReviewUrl(props.pointId)}/my-review`)
  if (state.status === 'loading') return <p className="empty-state" role="status">Загружаем ваш отзыв…</p>
  if (state.status === 'error') {
    return (
      <div className="review-form">
        <p className="review-error" role="alert">Не удалось загрузить ваш отзыв.</p>
        <button className="profile-button profile-button--quiet" type="button" onClick={retry}>Повторить</button>
      </div>
    )
  }
  return <ReviewForm {...props} existing={state.data.review} />
}

function ReviewForm({ pointId, worldId, session, initialDraft, onComplete, existing }: Props & { existing: Review | null }) {
  const member = session?.user
  const [saved, setSaved] = useState(existing)
  const [editing, setEditing] = useState(!existing || !!initialDraft)
  const [rating, setRating] = useState(initialDraft?.rating ?? existing?.rating ?? 0)
  const [body, setBody] = useState(initialDraft?.body ?? existing?.body ?? '')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [expired, setExpired] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)
  const attempt = useRef<{ rating: number; body: string; requestId: string }>(null)
  const group = useId()
  const longBody = Array.from(body.trim()).length > reviewBodyLimit

  useEffect(() => {
    if (initialDraft) heading.current?.focus()
  }, [initialDraft])

  function signIn() {
    try {
      saveReviewDraft({ worldId, pointId, rating, body })
      location.assign(discordLoginUrl)
    } catch {
      setError('Браузер не смог сохранить черновик. Разрешите хранилище сайта и попробуйте снова.')
    }
  }

  function complete(published: boolean) {
    clearReviewDraft(worldId, pointId)
    onComplete(published)
  }

  function cancelEdit() {
    if (!saved) return
    setRating(saved.rating)
    setBody(saved.body ?? '')
    setError('')
    setExpired(false)
    setEditing(false)
    complete(false)
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving || !rating || longBody) return
    setSaving(true)
    setError('')
    setExpired(false)
    try {
      const text = body.trim()
      if (attempt.current?.rating !== rating || attempt.current.body !== text) {
        attempt.current = { rating, body: text, requestId: newReviewRequestId() }
      }
      const result = await postReview(`${pointReviewUrl(pointId)}/reviews`, attempt.current, !!member)
      setSaved(result)
      setRating(result.rating)
      setBody(result.body ?? '')
      setEditing(false)
      attempt.current = null
      complete(result.status === 'published')
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : 'Не удалось сохранить отзыв.')
      setExpired(failure instanceof ReviewRequestError && failure.status === 401)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="review-form">
      <h4 tabIndex={-1} ref={heading}>{member && saved ? 'Ваш отзыв' : 'Оставить отзыв'}</h4>
      {!member && saved ? (
        <p role="status">{saved.status === 'pending'
          ? 'Отзыв отправлен на модерацию. Сроки и публикация не гарантированы.'
          : states[saved.status]}</p>
      ) : (
        <>
          {saved && <p role="status">
            {states[saved.status]} {saved.published && saved.status !== 'published' && 'Предыдущая версия остаётся в рейтинге.'}
          </p>}
          {saved && !editing ? (
            <>
              <ReviewStars rating={saved.rating} />
              {saved.body && <p className="review-text">{saved.body}</p>}
              <button className="profile-button" type="button" onClick={() => setEditing(true)}>Редактировать отзыв</button>
            </>
          ) : (
            <form onSubmit={submit}>
              <fieldset className="review-rating" disabled={saving}>
                <legend>Оценка</legend>
                <div className="rating-options">
                  {ratings.map((option) => (
                    <label className="rating-option" key={option}>
                      <input type="radio" name={group} required
                        aria-label={`${option} из 5 звёзд`} checked={rating === option} onChange={() => setRating(option)} />
                      <span aria-hidden="true">{rating >= option ? '★' : '☆'}</span>
                    </label>
                  ))}
                </div>
              </fieldset>
              <label className="review-body">Текст (необязательно)
                <textarea rows={3} value={body} disabled={saving} aria-invalid={longBody}
                  aria-describedby={longBody ? `${group}-length` : undefined}
                  onChange={(event) => setBody(event.target.value)} />
              </label>
              {longBody && (
                <p className="review-error" id={`${group}-length`}>Сократите текст до {reviewBodyLimit} символов.</p>
              )}
              {member ? (
                <p>{member.isPlayer ? 'Подтверждённым игрокам PWGood отзывы публикуются сразу.' : 'Отзыв отправится на модерацию.'}</p>
              ) : (
                <p>Гостевые отзывы проходят модерацию. Сроки и публикация не гарантированы.</p>
              )}
              {error && <p className="review-error" role="alert">{error}</p>}
              <div className="profile-actions">
                <button className="profile-button" type="submit" disabled={saving || longBody || expired}>
                  {saving ? 'Сохраняем…' : saved ? 'Сохранить отзыв' : 'Отправить отзыв'}
                </button>
                {saved && <button className="profile-button profile-button--quiet" type="button" disabled={saving}
                  onClick={cancelEdit}>Отмена</button>}
              </div>
              {session?.loginAvailable && (!member || expired) && (
                <button className="profile-button profile-button--quiet" type="button" disabled={saving}
                  onClick={signIn}>Войти через Discord с черновиком</button>
              )}
            </form>
          )}
        </>
      )}
    </div>
  )
}

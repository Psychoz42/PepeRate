import { useEffect, useRef, useState } from 'react'
import { ProfileDialog } from './PlayerProfiles'
import { ReviewStars } from './PointReview'
import { postReview, reviewQueueUrl, ReviewRequestError, type Review, type ReviewPage } from './reviewApi'
import { useApi } from './useApi'

type World = { id: string; name: string }
type Decision = 'approve' | 'reject'
const dateFormat = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'short' })

export function ReviewModeration({ worlds, onClose, onPublished }: {
  worlds: World[]
  onClose: () => void
  onPublished: () => void
}) {
  const [opened, setOpened] = useState<Review | null>(null)
  const [pages, setPages] = useState<number[]>([])
  const after = pages.at(-1)
  return (
    <ProfileDialog title="Модерация отзывов" onClose={onClose} className="review-dialog">
      {opened ? (
        <ReviewDecision review={opened} worlds={worlds} onBack={() => setOpened(null)} onPublished={onPublished} />
      ) : (
        <ReviewQueue key={after ?? 'first'} after={after} worlds={worlds} onOpen={setOpened}
          onPrevious={() => setPages((cursors) => cursors.slice(0, -1))}
          onNext={(cursor) => setPages((cursors) => [...cursors, cursor])} />
      )}
    </ProfileDialog>
  )
}

function ReviewQueue({ after, worlds, onOpen, onPrevious, onNext }: {
  after?: number
  worlds: World[]
  onOpen: (review: Review) => void
  onPrevious: () => void
  onNext: (cursor: number) => void
}) {
  const { state, retry } = useApi<ReviewPage>(after === undefined ? reviewQueueUrl : `${reviewQueueUrl}?after=${after}`)
  const page = state.status === 'loaded' ? state.data : null
  const nextAfter = page?.nextAfter ?? undefined
  return (
    <div className="review-queue">
      {state.status === 'loading' && <p role="status">Загружаем отзывы…</p>}
      {state.status === 'error' && <p className="review-error" role="alert">Не удалось загрузить очередь отзывов.</p>}
      {page?.reviews.length === 0 && <p role="status">На этой странице нет отзывов на модерации.</p>}
      {page && page.reviews.length > 0 && (
        <ul className="review-list">
          {page.reviews.map((review) => (
            <li key={review.id}>
              <button className="review-queue-row" type="button" onClick={() => onOpen(review)}>
                <strong>{review.pointName}</strong>
                <span>{reviewInfo(review, worlds)}</span>
                <ReviewStars rating={review.rating} />
                <time dateTime={review.updatedAt}>{dateFormat.format(new Date(review.updatedAt))}</time>
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="profile-actions">
        {after !== undefined && (
          <button className="profile-button profile-button--quiet" type="button" onClick={onPrevious}>Предыдущая страница</button>
        )}
        {nextAfter !== undefined && (
          <button className="profile-button" type="button" onClick={() => onNext(nextAfter)}>Следующая страница</button>
        )}
        {state.status !== 'loading' && (
          <button className="profile-button profile-button--quiet" type="button" onClick={retry}>
            {state.status === 'error' ? 'Повторить' : 'Обновить очередь'}
          </button>
        )}
      </div>
    </div>
  )
}

function ReviewDecision({ review, worlds, onBack, onPublished }: {
  review: Review
  worlds: World[]
  onBack: () => void
  onPublished: () => void
}) {
  const heading = useRef<HTMLHeadingElement>(null)
  const [saving, setSaving] = useState(false)
  const [decision, setDecision] = useState<Decision>()
  const [error, setError] = useState('')
  const [conflict, setConflict] = useState(false)

  useEffect(() => { heading.current?.focus() }, [])

  async function decide(action: Decision) {
    if (saving || decision || conflict) return
    setSaving(true)
    setError('')
    try {
      await postReview(`${reviewQueueUrl}/${review.id}/${action}`, { revision: review.revision })
      if (action === 'approve') onPublished()
      setDecision(action)
    } catch (failure) {
      if (failure instanceof ReviewRequestError && failure.status === 409) {
        setConflict(true)
        setError('Отзыв изменился или решение уже принято. Вернитесь в очередь, чтобы увидеть её текущее состояние.')
      } else {
        setError(failure instanceof Error ? failure.message : 'Не удалось сохранить решение.')
      }
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="review-decision">
      <button className="profile-button profile-button--quiet" type="button" disabled={saving} onClick={onBack}>
        К очереди
      </button>
      <h3 ref={heading} tabIndex={-1}>{review.pointName}</h3>
      <p>{reviewInfo(review, worlds)}</p>
      <time dateTime={review.updatedAt}>{dateFormat.format(new Date(review.updatedAt))}</time>
      <div className="review-version">
        <h4>{review.published ? 'Новая версия' : 'Отзыв'}</h4>
        <ReviewStars rating={review.rating} />
        {review.body ? <p className="review-text">{review.body}</p> : <p>Оценка без текста</p>}
      </div>
      {review.published && (
        <div className="review-version">
          <h4>Предыдущая публикация</h4>
          <ReviewStars rating={review.published.rating} />
          {review.published.body ? <p className="review-text">{review.published.body}</p> : <p>Оценка без текста</p>}
        </div>
      )}
      {error && <p className="review-error" role="alert">{error}</p>}
      {decision ? (
        <p role="status">{decision === 'approve' ? 'Отзыв опубликован.' : 'Отзыв отклонён.'}</p>
      ) : !conflict && (
        <div className="profile-actions">
          <button className="profile-button" type="button" disabled={saving} onClick={() => { void decide('approve') }}>
            Одобрить и опубликовать
          </button>
          <button className="profile-button profile-button--quiet" type="button" disabled={saving}
            onClick={() => { void decide('reject') }}>Отклонить</button>
        </div>
      )}
    </div>
  )
}

function reviewInfo(review: Review, worlds: World[]) {
  const world = worlds.find((item) => item.id === review.world)?.name ?? review.world
  return `${world} · ${review.authorName ?? 'Гость'}`
}

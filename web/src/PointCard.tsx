import { useEffect, useRef, useState } from 'react'
import type { Session } from './AccountMenu'
import { PointReview, ReviewStars } from './PointReview'
import type { EditSnapshot } from './pointSubmissionApi'
import type { ReviewDraft } from './reviewDraft'
import { siteUrl } from './siteUrl'
import { useApi } from './useApi'

export type PointKind = 'public_space' | 'build'

export type PointSummary = {
  id: string
  kind: PointKind
  name: string
  x: number
  z: number
}

type Photo = { url: string; alt: string; caption: string }

type Review = {
  id: string
  rating: number
  author: string | null
  text: string | null
}

type PointDetails = PointSummary & {
  worldId: string
  description: string
  authors: { name: string }[]
  photos: Photo[]
  rating: { average: number | null; count: number }
  reviews: Review[]
}

export const pointKindLabels: Record<PointKind, string> = {
  public_space: 'Общественное место',
  build: 'Постройка',
}

const scoreFormat = new Intl.NumberFormat('ru', { minimumFractionDigits: 1, maximumFractionDigits: 1 })
const scorePlural = new Intl.PluralRules('ru')
const scoreNouns: Record<string, string> = { one: 'оценка', few: 'оценки', many: 'оценок' }

function Coordinates({ point }: { point: PointSummary }) {
  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'error'>('idle')

  async function copy() {
    try {
      await navigator.clipboard.writeText(`${point.x}, ${point.z}`)
      setCopyState('copied')
    } catch {
      setCopyState('error')
    }
  }

  return (
    <div className="place-coordinates">
      <div className="place-coordinate-values">
        <span><b>X</b> {point.x}</span>
        <span><b>Z</b> {point.z}</span>
      </div>
      <button type="button" onClick={copy} aria-label="Копировать координаты">
        <span className="copy-icon" aria-hidden="true" />
        {copyState === 'copied' ? 'Скопировано' : 'Копировать'}
      </button>
      <span className={copyState === 'error' ? 'copy-status' : 'sr-only'} role="status">
        {copyState === 'copied' && 'Координаты скопированы'}
        {copyState === 'error' && 'Выделите и скопируйте координаты вручную.'}
      </span>
    </div>
  )
}

function Reviews({ reviews }: { reviews: Review[] }) {
  return (
    <>
      {reviews.length === 0 ? (
        <p className="empty-state">Отзывов пока нет.</p>
      ) : (
        <ul className="review-list">
          {reviews.map((review) => (
            <li key={review.id} className="review">
              <div className="review-header">
                <strong>{review.author ?? 'Гость'}</strong>
                <ReviewStars rating={review.rating} />
              </div>
              {review.text && <p>{review.text}</p>}
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

export function PointCard({
  selected,
  world,
  onClose,
  pointRefresh,
  reviewsRefresh,
  session,
  reviewDraft,
  onEdit,
  onReviewComplete,
}: {
  selected: PointSummary
  world: { id: string; name: string }
  onClose: () => void
  pointRefresh: number
  reviewsRefresh: number
  session: Session | null
  reviewDraft?: ReviewDraft
  onEdit: (pointId: string, snapshot: EditSnapshot) => void
  onReviewComplete: (published: boolean) => void
}) {
  const url = `/api/v1/worlds/${encodeURIComponent(world.id)}/points/${encodeURIComponent(selected.id)}`
  const { state, retry } = useApi<{ point: PointDetails }>(url, pointRefresh + reviewsRefresh)
  const heading = useRef<HTMLHeadingElement>(null)
  const user = session?.user

  useEffect(() => {
    heading.current?.focus({ preventScroll: true })
  }, [])

  const point = state.status === 'loaded' ? state.data.point : null
  const average = point?.rating.average ?? null

  return (
    <>
      <div className="place-card-toolbar">
        <div className="place-context">
          <span className={`place-symbol place-symbol--${selected.kind}`} aria-hidden="true" />
          <span>{pointKindLabels[selected.kind]}</span>
          <span className="place-context-world">{world.name}</span>
        </div>
        <button className="panel-dismiss" type="button" aria-label="Закрыть карточку" onClick={onClose}>×</button>
      </div>
      <div className="place-card-content">
        <h2 id="active-place-title" ref={heading} tabIndex={-1}>{selected.name}</h2>
        {state.status === 'loading' && <p className="empty-state" role="status">Загружаем карточку…</p>}
        {state.status === 'error' && (
          <div className="places-error" role="alert">
            <p>Не удалось загрузить карточку.</p>
            <button className="retry" type="button" onClick={retry}>Повторить</button>
          </div>
        )}
        {point && (
          <>
            <div className="place-rating">
              <span className="rating-star" aria-hidden="true">★</span>
              {average === null ? (
                <span>Пока без оценок</span>
              ) : (
                <>
                  <strong aria-label={`${scoreFormat.format(average)} из 5`}>{scoreFormat.format(average)}</strong>
                  <span>{point.rating.count} {scoreNouns[scorePlural.select(point.rating.count)]}</span>
                </>
              )}
            </div>
            <Coordinates point={point} />
            {point.photos.map((photo, index) => (
              <figure className="place-photo" key={`${photo.url}-${index}`}>
                <img src={siteUrl(photo.url)} alt={photo.alt} loading={index === 0 ? 'eager' : 'lazy'} />
                {photo.caption && <figcaption>{photo.caption}</figcaption>}
              </figure>
            ))}
            {point.description && <p className="place-description">{point.description}</p>}
            {point.authors.length > 0 && (
              <section className="place-section" aria-labelledby="place-authors-title">
                <h3 id="place-authors-title">{point.authors.length === 1 ? 'Автор' : 'Авторы'}</h3>
                <ul className="author-list">
                  {point.authors.map((author, index) => (
                    <li key={`${author.name}-${index}`}>{author.name}</li>
                  ))}
                </ul>
              </section>
            )}
            {(user?.isPlayer || user?.isAdmin) && (
              <PointEditButton key={`${user.discordId}-${pointRefresh}`} url={url} onEdit={(snapshot) => onEdit(point.id, snapshot)} />
            )}
            <section className="place-section" aria-labelledby="place-reviews-title">
              <h3 id="place-reviews-title">Отзывы</h3>
              <PointReview pointId={point.id} worldId={world.id} session={session} initialDraft={reviewDraft}
                onComplete={onReviewComplete} />
              <Reviews reviews={point.reviews} />
            </section>
          </>
        )}
      </div>
    </>
  )
}

function PointEditButton({ url, onEdit }: { url: string; onEdit: (snapshot: EditSnapshot) => void }) {
  const { state } = useApi<EditSnapshot>(`${url}/edit`)
  if (state.status !== 'loaded') return null
  const snapshot = state.data
  return (
    <button className="profile-button profile-button--quiet point-edit-trigger" type="button" aria-haspopup="dialog"
      onClick={() => onEdit(snapshot)}>Предложить изменение</button>
  )
}

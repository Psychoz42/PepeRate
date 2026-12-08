import { siteUrl } from './siteUrl'

export type ReviewContent = { rating: number; body: string | null }

export type Review = ReviewContent & {
  id: number
  revision: number
  pointId: string
  pointName: string
  world: string
  authorName: string | null
  status: 'pending' | 'published' | 'rejected'
  updatedAt: string
  published: ReviewContent | null
}

export type ReviewPage = { reviews: Review[]; nextAfter: number | null }

export const reviewQueueUrl = '/api/v1/admin/reviews'
export const discordLoginUrl = siteUrl('/api/v1/auth/discord/login')
export const reviewBodyLimit = 2000

export function pointReviewUrl(pointId: string) {
  return `/api/v1/points/${encodeURIComponent(pointId)}`
}

export class ReviewRequestError extends Error {
  constructor(readonly status: number, message: string) {
    super(message)
  }
}

export async function postReview(url: string, body: object, requireSession = false): Promise<Review> {
  const headers = new Headers({ 'Content-Type': 'application/json' })
  if (requireSession) headers.set('X-PepeRate-Require-Session', 'true')

  const response = await fetch(siteUrl(url), { method: 'POST', headers, body: JSON.stringify(body) }).catch(() => {
    throw new Error('Нет связи с сайтом. Попробуйте ещё раз.')
  })
  if (!response.ok) {
    const messages: Record<number, string> = {
      400: 'Проверьте оценку и длину текста.',
      401: 'Сессия истекла. Войдите через Discord снова.',
      403: 'Требуется доступ администратора.',
      404: 'Запись больше недоступна.',
      429: 'Достигнут лимит гостевых отзывов. Попробуйте позже.',
    }
    throw new ReviewRequestError(response.status, messages[response.status] ?? 'Не удалось сохранить данные. Попробуйте ещё раз.')
  }
  const { review }: { review: Review } = await response.json()
  return review
}

export function newReviewRequestId() {
  if (crypto.randomUUID) return crypto.randomUUID()
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

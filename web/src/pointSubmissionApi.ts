import type { PointKind } from './PointCard'
import { siteUrl } from './siteUrl'

export type PointWorld = { id: string; name: string }
export type PointBlock = { x: number; z: number }
export type SubmissionAuthor = { name: string; discordId?: string; discordUsername?: string }
export type SubmissionPhoto = { url: string; alt: string; caption: string; position: number }
export type PlaceSnapshot = PointBlock & {
  worldId: string
  kind: PointKind
  name: string
  description: string
  authors: SubmissionAuthor[]
  photos: SubmissionPhoto[]
}
export type EditSnapshot = PlaceSnapshot & { revision: number }
type Status = 'pending' | 'approved' | 'rejected'
export type SubmissionResult = { id: string; pointId: string | null; status: Status }
export type SubmissionSummary = SubmissionResult & {
  worldId: string
  name: string
  submittedBy: string
  submittedAt: string
  isEdit: boolean
}
export type Submission = SubmissionSummary & PlaceSnapshot & { rejectionReason: string }

export const submissionsUrl = '/api/v1/point-submissions'
export const queueUrl = '/api/v1/admin/point-submissions'

const errors: Record<string, string> = {
  login_required: 'Сессия истекла. Войдите снова через Discord.',
  player_role_required: 'Требуется подтверждённая роль игрока PWGood. Проверьте её в меню аккаунта.',
  point_author_required: 'Предложить изменение может автор места.',
  admin_required: 'Требуется доступ администратора.',
  author_consent_required: 'Подтвердите согласие авторов.',
  invalid_point_authors: 'Проверьте список авторов. Для постройки нужен хотя бы один автор.',
  invalid_point_photos: 'Добавьте до шести фотографий PNG или JPEG размером до 8 МБ и до 16 мегапикселей каждая.',
  point_upload_too_large: 'Общий размер фотографий слишком большой.',
  invalid_point_submission: 'Проверьте название, мир, координаты и остальные поля.',
  point_revision_changed: 'Карточка уже изменилась. Сравните с опубликованной версией. Для новой правки откройте карточку заново.',
  point_submission_decided: 'Решение по заявке уже принято. Вернитесь к списку и откройте её снова.',
  point_resource_not_found: 'Запись больше недоступна.',
}

export async function sendPointRequest(url: string, init: RequestInit): Promise<SubmissionResult> {
  const response = await fetch(siteUrl(url), { method: 'POST', ...init }).catch(() => {
    throw new Error('Нет связи с сайтом. Попробуйте ещё раз.')
  })
  if (!response.ok) {
    const body: { error?: string } = await response.json().catch(() => ({}))
    throw new Error(errors[body.error ?? ''] ?? 'Не удалось сохранить данные. Попробуйте ещё раз.')
  }
  return response.json()
}

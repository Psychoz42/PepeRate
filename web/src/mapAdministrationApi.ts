import { siteUrl } from './siteUrl'
import type { MapMetadata } from './WorldMap'

export type MapImport = {
  id: string
  status: 'queued' | 'processing' | 'ready' | 'failed'
  error: string | null
  map: MapMetadata | null
  createdAt: string
}

export type MapImportList = { activeVersion: string | null; imports: MapImport[] }

const requestErrors: Record<string, string> = {
  invalid_map_upload: 'Выберите файл PNG и проверьте координаты привязки.',
  invalid_map_origin: 'Введите целые координаты X и Z от −2147483648 до 2147483647.',
  map_file_too_large: 'Файл превышает лимит 64 МиБ.',
  map_import_busy: 'Сервер уже готовит карту. Дождитесь окончания обработки и повторите загрузку.',
  map_import_not_ready: 'Эта версия ещё готовится. Откройте предпросмотр после обработки.',
  map_import_not_found: 'Загрузка больше недоступна. Обновите список загрузок.',
  world_not_found: 'Мир больше недоступен.',
}

const importErrors: Record<string, string> = {
  invalid_map_png: 'Не удалось прочитать PNG. Проверьте файл или экспортируйте карту заново.',
  invalid_map_dimensions: 'Нужен квадратный PNG со стороной до 8192 пикселей.',
  map_import_interrupted: 'Подготовка была прервана. Загрузите файл заново.',
  map_import_timed_out: 'Сервер не успел подготовить карту за две минуты. Попробуйте загрузить меньший экспорт.',
  map_import_failed: 'Не удалось подготовить подложку. Попробуйте загрузить файл ещё раз.',
}

export function mapImportError(code: string | null) {
  return code && Object.hasOwn(importErrors, code) ? importErrors[code] : importErrors.map_import_failed
}

export class MapRequestError extends Error {
  constructor(readonly status: number, message: string) {
    super(message)
  }
}

export async function mapRequest<T>(url: string, init: RequestInit, fallback: string): Promise<T> {
  const response = await fetch(siteUrl(url), { ...init, cache: 'no-store' }).catch(() => {
    throw new Error('Нет связи с сайтом. Попробуйте ещё раз.')
  })
  if (!response.ok) {
    const body: { error?: string } | null = await response.json().catch(() => null)
    const code = body?.error
    const statusMessages: Record<number, string> = {
      401: 'Сессия истекла. Войдите через Discord снова.',
      403: 'Для управления картами нужны права администратора.',
      413: requestErrors.map_file_too_large,
    }
    throw new MapRequestError(response.status,
      code && Object.hasOwn(requestErrors, code) ? requestErrors[code] : statusMessages[response.status] ?? fallback)
  }
  return response.json()
}

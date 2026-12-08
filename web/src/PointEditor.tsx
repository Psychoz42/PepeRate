import { useState, type FormEvent } from 'react'
import type { SessionUser } from './AccountMenu'
import { pointKindLabels, type PointKind } from './PointCard'
import { PlayerResults, searchPattern, type PlayerProfile } from './PlayerProfiles'
import {
  sendPointRequest,
  submissionsUrl,
  type EditSnapshot,
  type PointBlock,
  type PointWorld,
  type SubmissionAuthor,
  type SubmissionResult,
} from './pointSubmissionApi'
import { siteUrl } from './siteUrl'

const maxPhotos = 6
const maxPhotoBytes = 8 * 1024 * 1024
const maxAuthors = 20

type Props = {
  user: SessionUser
  worlds: PointWorld[]
  worldId: string
  block?: PointBlock
  current?: { pointId: string; snapshot: EditSnapshot }
  direct: boolean
  onComplete: (result: SubmissionResult) => void
}

export function PointEditor({ user, worlds, worldId, block, current, direct, onComplete }: Props) {
  const previous = current?.snapshot
  const submittingNew = !current && !direct
  const [form, setForm] = useState({
    worldId: previous?.worldId ?? worldId,
    x: String(previous?.x ?? block?.x ?? ''),
    z: String(previous?.z ?? block?.z ?? ''),
    kind: previous?.kind ?? 'build' as PointKind,
    name: previous?.name ?? '',
    description: previous?.description ?? '',
  })
  const [authors, setAuthors] = useState<SubmissionAuthor[]>(previous?.authors ?? [])
  const [keptPhotos, setKeptPhotos] = useState(previous?.photos.map((photo) => photo.position) ?? [])
  const [uploads, setUploads] = useState<File[]>([])
  const [hasConsent, setHasConsent] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [uploadError, setUploadError] = useState('')
  const [requestId] = useState(() => crypto.randomUUID())
  const authorIds = authors.flatMap((author) => author.discordId ? [author.discordId] : [])
  const requiresConsent = submittingNew || authorIds.some((id) => !previous?.authors.some((author) => author.discordId === id))
  const photoCount = uploads.length + keptPhotos.length

  function update<K extends keyof typeof form>(field: K, value: (typeof form)[K]) {
    setForm((existing) => ({ ...existing, [field]: value }))
  }

  function addAuthor(profile: PlayerProfile) {
    setAuthors((existing) => [...existing, {
      discordId: profile.discordId,
      discordUsername: profile.discordUsername,
      name: profile.minecraftUsername,
    }])
    setHasConsent(false)
  }

  function addPhotos(files: File[]) {
    setUploadError('')
    if (files.some((file) => file.size > maxPhotoBytes || !/\.(jpe?g|png)$/i.test(file.name))) {
      setUploadError('Выберите файлы PNG или JPEG размером до 8 МБ каждый.')
      return
    }
    if (photoCount + files.length > maxPhotos) {
      setUploadError('В карточке может быть до шести фотографий.')
      return
    }
    setUploads((existing) => [...existing, ...files])
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving) return
    setError('')
    if (form.kind === 'build' && !submittingNew && !authors.length) {
      setError('Добавьте автора постройки.')
      return
    }
    const body = new FormData()
    body.set('data', JSON.stringify({
      ...form,
      x: Number(form.x),
      z: Number(form.z),
      pointId: current?.pointId,
      revision: previous?.revision,
      keepPhotos: keptPhotos,
      consent: hasConsent,
      authorIds,
      requestId,
    }))
    uploads.forEach((file) => body.append('photos', file))
    setSaving(true)
    try {
      onComplete(await sendPointRequest(direct ? '/api/v1/admin/points' : submissionsUrl, { body }))
    } catch (error) {
      setError(error instanceof Error ? error.message : 'Не удалось отправить данные.')
    } finally {
      setSaving(false)
    }
  }

  return (
    <form className="point-editor profile-form" onSubmit={(event) => { void submit(event) }}>
      <fieldset disabled={saving}>
        <div className="point-field-grid">
          <label>Мир
            <select value={form.worldId} onChange={(event) => update('worldId', event.target.value)}>
              {worlds.map((world) => <option key={world.id} value={world.id}>{world.name}</option>)}
            </select>
          </label>
          <label>Тип
            <select value={form.kind} onChange={(event) => update('kind', event.target.value as PointKind)}>
              {Object.entries(pointKindLabels).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
            </select>
          </label>
          <label>Координата X
            <input type="number" step={1} min={-2147483648} max={2147483647} required value={form.x}
              onChange={(event) => update('x', event.target.value)} />
          </label>
          <label>Координата Z
            <input type="number" step={1} min={-2147483648} max={2147483647} required value={form.z}
              onChange={(event) => update('z', event.target.value)} />
          </label>
        </div>
        <label>Название
          <input value={form.name} required maxLength={100} onChange={(event) => update('name', event.target.value)} />
        </label>
        <label>Описание
          <textarea value={form.description} rows={4} maxLength={2000}
            onChange={(event) => update('description', event.target.value)} />
        </label>
      </fieldset>

      <fieldset disabled={saving}>
        <legend>Авторы</legend>
        {submittingNew && <p>Ваш аккаунт будет добавлен в список авторов.</p>}
        {authors.length > 0 && (
          <ul className="point-author-list">
            {authors.map((author, index) => (
              <li key={author.discordId ?? index}>
                <span>{author.name} {author.discordUsername && <small>@{author.discordUsername}</small>}</span>
                {author.discordId && <button className="profile-button profile-button--quiet" type="button"
                  aria-label={`Убрать автора ${author.name}`}
                  onClick={() => setAuthors((existing) => existing.filter((_, position) => position !== index))}>Убрать</button>}
              </li>
            ))}
          </ul>
        )}
        {authorIds.length + Number(submittingNew) < maxAuthors && (
          <AuthorSearch excludeIds={submittingNew ? [...authorIds, user.discordId] : authorIds} onSelect={addAuthor} />
        )}
        {requiresConsent && <label className="point-check">
          <input type="checkbox" checked={hasConsent} required onChange={(event) => setHasConsent(event.target.checked)} />
          <span>Все указанные авторы согласны на публикацию.</span>
        </label>}
      </fieldset>

      <fieldset disabled={saving}>
        <legend>Фотографии</legend>
        {previous && previous.photos.length > 0 && (
          <ul className="point-existing-photos">
            {previous.photos.map((photo) => (
              <li key={photo.position}>
                <label className="point-check">
                  <img src={siteUrl(photo.url)} alt={photo.alt} />
                  <input type="checkbox" checked={keptPhotos.includes(photo.position)} onChange={(event) => {
                    if (event.target.checked && photoCount === maxPhotos) {
                      setUploadError('Сначала освободите место для фотографии.')
                      return
                    }
                    setUploadError('')
                    setKeptPhotos((positions) => event.target.checked
                      ? [...positions, photo.position].sort((a, b) => a - b)
                      : positions.filter((position) => position !== photo.position))
                  }} />
                  <span>Оставить фото {photo.position + 1}</span>
                </label>
              </li>
            ))}
          </ul>
        )}
        {uploads.length > 0 && (
          <ul className="point-author-list">
            {uploads.map((file, index) => (
              <li key={index}>
                <span>{file.name}</span>
                <button className="profile-button profile-button--quiet" type="button" aria-label={`Убрать файл ${file.name}`}
                  onClick={() => { setUploads((files) => files.filter((_, position) => position !== index)); setUploadError('') }}>
                  Убрать
                </button>
              </li>
            ))}
          </ul>
        )}
        <label>Добавить файлы
          <input type="file" multiple accept="image/png,image/jpeg,.png,.jpg,.jpeg"
            disabled={photoCount >= maxPhotos}
            onChange={(event) => { addPhotos(Array.from(event.target.files ?? [])); event.target.value = '' }} />
        </label>
        <p className="profile-hint">До {maxPhotos} фотографий PNG или JPEG, до 8 МБ и 16 мегапикселей каждая.</p>
        {uploadError && <p role="alert" className="profile-error">{uploadError}</p>}
      </fieldset>
      {error && <p className="profile-error" role="alert">{error}</p>}
      <button className="profile-button" type="submit" disabled={saving}>
        {saving ? 'Отправляем…' : direct ? 'Опубликовать' : 'Отправить на модерацию'}
      </button>
    </form>
  )
}

function AuthorSearch({ excludeIds, onSelect }: { excludeIds: string[]; onSelect: (profile: PlayerProfile) => void }) {
  const [query, setQuery] = useState('')
  const [search, setSearch] = useState('')
  const valid = searchPattern.test(query.trim())

  function find() {
    if (valid) setSearch(query.trim())
  }

  return (
    <div>
      <label htmlFor="point-author-search">Ник Minecraft или @ник Discord</label>
      <div className="profile-search-row">
        <input id="point-author-search" type="search" value={query} autoComplete="off" spellCheck={false}
          onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => {
            if (event.key === 'Enter') { event.preventDefault(); find() }
          }} />
        <button className="profile-button" type="button" disabled={!valid} onClick={find}>Найти</button>
      </div>
      {search && <PlayerResults key={search} query={search} onSelect={(profile) => {
        onSelect(profile)
        setSearch('')
        setQuery('')
      }} excludeIds={excludeIds} />}
    </div>
  )
}

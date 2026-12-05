import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { MapRequestError, mapImportError, mapRequest, type MapImport, type MapImportList } from './mapAdministrationApi'
import { ProfileDialog } from './PlayerProfiles'
import type { PointSummary } from './PointCard'
import { useApi } from './useApi'
import { WorldMap, isBlockInBounds, type MapMetadata } from './WorldMap'
import './map-administration.css'

type World = { id: string; name: string }
type PendingAction = 'upload' | 'activate'

const worldStorageKey = 'peperate.mapAdminWorld'
const maxFileSize = 64 * 1024 * 1024
const minOrigin = -2147483648
const maxOrigin = 2147483647
const dateFormat = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'medium' })
const emptyPoints: PointSummary[] = []

const statusLabels: Record<MapImport['status'], string> = {
  queued: 'В очереди',
  processing: 'Подготовка подложки…',
  ready: 'Готова к предпросмотру',
  failed: 'Ошибка подготовки',
}

function isPending({ status }: MapImport) {
  return status === 'queued' || status === 'processing'
}

function requestMessage(failure: unknown, fallback: string) {
  return failure instanceof Error ? failure.message : fallback
}

export function MapAdministration({ worlds, initialWorld, onClose, onPublished, onOpenWorld }: {
  worlds: World[]
  initialWorld: World
  onClose: () => void
  onPublished: (worldId: string) => void
  onOpenWorld: (worldId: string) => void
}) {
  const [worldId, setWorldId] = useState(() => {
    try { return sessionStorage.getItem(worldStorageKey) ?? initialWorld.id }
    catch { return initialWorld.id }
  })
  const [pending, setPending] = useState<PendingAction>()
  const world = worlds.find(({ id }) => id === worldId) ?? initialWorld

  useEffect(() => {
    try { sessionStorage.setItem(worldStorageKey, world.id) }
    catch { /* The dialog still works without browser storage. */ }
  }, [world.id])

  return (
    <ProfileDialog title="Управление картами" className="map-admin-dialog" onClose={onClose} closeDisabled={!!pending}>
      <WorldImports key={world.id} world={world} worlds={worlds} onWorld={setWorldId}
        pending={pending} onPending={setPending} onPublished={onPublished} onOpenWorld={onOpenWorld} />
    </ProfileDialog>
  )
}

function WorldImports({ world, worlds, onWorld, pending, onPending, onPublished, onOpenWorld }: {
  world: World
  worlds: World[]
  onWorld: (worldId: string) => void
  pending?: PendingAction
  onPending: (action?: PendingAction) => void
  onPublished: (worldId: string) => void
  onOpenWorld: (worldId: string) => void
}) {
  const url = `/api/v1/admin/worlds/${encodeURIComponent(world.id)}/map-imports`
  const [list, setList] = useState<MapImportList>()
  const [listError, setListError] = useState('')
  const [actionError, setActionError] = useState('')
  const [refresh, setRefresh] = useState(0)
  const [preview, setPreview] = useState<MapMetadata>()
  const hasPendingImport = list?.imports.some(isPending) ?? false

  useEffect(() => {
    const controller = new AbortController()
    let timer: number | undefined

    async function load() {
      try {
        const result = await mapRequest<MapImportList>(url, { signal: controller.signal }, 'Не удалось загрузить список.')
        if (controller.signal.aborted) return
        setList(result)
        setListError('')
        if (result.imports.some(isPending)) timer = window.setTimeout(load, 1500)
      } catch (failure) {
        if (controller.signal.aborted) return
        setListError(requestMessage(failure, 'Не удалось загрузить список.'))
        if (!(failure instanceof MapRequestError) || failure.status >= 500) {
          timer = window.setTimeout(load, 3000)
        }
      }
    }

    void load()
    return () => { controller.abort(); window.clearTimeout(timer) }
  }, [url, refresh])

  function reload() {
    setRefresh((revision) => revision + 1)
  }

  async function upload(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending || hasPendingImport) return
    setActionError('')
    const form = event.currentTarget
    const body = new FormData(form)
    const file = body.get('file')
    if (!(file instanceof File) || file.size === 0) {
      setActionError('Выберите PNG с картой мира.')
      return
    }
    if (file.size > maxFileSize) {
      setActionError('Файл превышает лимит 64 МиБ.')
      return
    }
    body.set('originX', String(Number(body.get('originX'))))
    body.set('originZ', String(Number(body.get('originZ'))))

    onPending('upload')
    try {
      const { import: job } = await mapRequest<{ import: MapImport }>(url, { method: 'POST', body },
        'Не удалось загрузить PNG. Попробуйте ещё раз.')
      setList((current) => ({
        activeVersion: current?.activeVersion ?? null,
        imports: [job, ...(current?.imports.filter(({ id }) => id !== job.id) ?? [])],
      }))
      form.reset()
    } catch (failure) {
      setActionError(requestMessage(failure, 'Не удалось загрузить PNG.'))
    } finally {
      reload()
      onPending()
    }
  }

  async function activate(metadata: MapMetadata) {
    if (pending || metadata.version === list?.activeVersion) return
    onPending('activate')
    setActionError('')
    try {
      const { map } = await mapRequest<{ map: MapMetadata }>(`${url}/${encodeURIComponent(metadata.version)}/activate`,
        { method: 'POST' }, 'Не удалось включить карту. Попробуйте ещё раз.')
      setList((current) => ({ activeVersion: map.version, imports: current?.imports ?? [] }))
      onPublished(world.id)
    } catch (failure) {
      setActionError(requestMessage(failure, 'Не удалось включить карту.'))
    } finally {
      reload()
      onPending()
    }
  }

  if (preview) {
    return (
      <MapPreview metadata={preview} world={world} active={list?.activeVersion === preview.version}
        activating={pending === 'activate'} error={actionError}
        onBack={() => {
          setPreview(undefined)
          setActionError('')
          requestAnimationFrame(() => document.getElementById(`map-preview-${preview.version}`)?.focus())
        }}
        onActivate={() => { void activate(preview) }}
        onOpenWorld={() => onOpenWorld(world.id)} />
    )
  }

  return (
    <div className="map-admin-body">
      <label className="map-admin-field">
        Мир
        <select value={world.id} onChange={(event) => onWorld(event.target.value)} disabled={!!pending}>
          {worlds.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
        </select>
      </label>
      <form className="profile-form" onSubmit={(event) => { void upload(event) }}>
        <fieldset className="map-admin-upload" disabled={!!pending || hasPendingImport}>
          <label className="map-admin-field">
            PNG карты
            <input type="file" name="file" accept=".png,image/png" aria-describedby="map-file-note" required />
          </label>
          <p id="map-file-note">Квадратный PNG из Xaero’s World Map, до 8192 × 8192 пикселей и 64 МиБ.</p>
          <fieldset className="map-admin-anchor" aria-describedby="map-anchor-note">
            <legend>Узел сетки (0, 0)</legend>
            <p id="map-anchor-note">Координаты на PNG от верхнего левого угла. X растёт вправо, Z вниз.</p>
            <div className="map-admin-coordinates">
              <label className="map-admin-field">
                X на PNG
                <input type="number" name="originX" min={minOrigin} max={maxOrigin} step={1} required />
              </label>
              <label className="map-admin-field">
                Z на PNG
                <input type="number" name="originZ" min={minOrigin} max={maxOrigin} step={1} required />
              </label>
            </div>
          </fieldset>
          <button type="submit" className="profile-button">
            {pending === 'upload' ? 'Загружаем PNG…' : 'Подготовить карту'}
          </button>
        </fieldset>
        {pending === 'upload' && <p className="sr-only" role="status">Загружаем PNG…</p>}
        {actionError && <p className="profile-error" role="alert">{actionError}</p>}
      </form>

      <section className="map-imports" aria-labelledby="map-imports-heading">
        <div className="map-imports-heading">
          <h3 id="map-imports-heading">Загрузки</h3>
          {(list || listError) && (
            <button type="button" className="profile-button profile-button--quiet" onClick={reload}>Обновить список</button>
          )}
        </div>
        {listError && <p className="profile-error" role="alert">{listError}</p>}
        {!list && !listError && <p role="status">Загружаем список…</p>}
        {list?.imports.length === 0 && <p>Новых загрузок для этого мира ещё нет.</p>}
        {hasPendingImport && <p>Окно можно закрыть. Подготовка продолжится.</p>}
        {list && list.imports.length > 0 && (
          <ul className="map-import-list">
            {list.imports.map((job) => {
              const metadata = job.map
              const active = job.id === list.activeVersion
              return (
                <li key={job.id}>
                  <div className="map-import-info">
                    <strong role="status">{active ? 'Включена' : statusLabels[job.status]}</strong>
                    <time dateTime={job.createdAt}>{dateFormat.format(new Date(job.createdAt))}</time>
                    {metadata && (
                      <p>{metadata.size} × {metadata.size} px · Узел X {metadata.originX}, Z {metadata.originZ}</p>
                    )}
                    {job.status === 'failed' && <p className="profile-error" role="alert">{mapImportError(job.error)}</p>}
                  </div>
                  {job.status === 'ready' && metadata && (
                    <button id={`map-preview-${job.id}`} type="button" className="profile-button profile-button--quiet"
                      disabled={!!pending} onClick={() => { setActionError(''); setPreview(metadata) }}>
                      Предпросмотр
                    </button>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </section>
    </div>
  )
}

function MapPreview({ metadata, world, active, activating, error, onBack, onActivate, onOpenWorld }: {
  metadata: MapMetadata
  world: World
  active: boolean
  activating: boolean
  error: string
  onBack: () => void
  onActivate: () => void
  onOpenWorld: () => void
}) {
  const heading = useRef<HTMLHeadingElement>(null)
  const places = useApi<{ points: PointSummary[] }>(`/api/v1/worlds/${encodeURIComponent(world.id)}/points`)
  const [selected, setSelected] = useState<PointSummary | null>(null)
  const [tileStatus, setTileStatus] = useState<'loading' | 'loaded' | 'error'>('loading')
  const [tileAttempt, setTileAttempt] = useState(0)
  const points = places.state.status === 'loaded' ? places.state.data.points : emptyPoints
  const outside = points.filter((point) => !isBlockInBounds(point, metadata.bounds)).length

  useEffect(() => { heading.current?.focus() }, [])

  const updateTiles = useCallback((status: 'loaded' | 'error') => {
    setTileStatus((previous) => previous === 'error' ? previous : status)
  }, [])

  return (
    <section className="map-preview" aria-labelledby="map-preview-heading">
      <div className="map-preview-heading">
        <h3 id="map-preview-heading" ref={heading} tabIndex={-1}>Предпросмотр карты {world.name}</h3>
        <button type="button" className="profile-button profile-button--quiet" disabled={activating} onClick={onBack}>
          К списку загрузок
        </button>
      </div>
      <div className="map-frame map-preview-frame">
        <WorldMap key={tileAttempt} metadata={metadata} worldId={world.id} points={points}
          selected={selected} onSelect={setSelected} initialOverview onTileResult={updateTiles} />
      </div>
      {tileStatus === 'loading' && <p role="status">Загружаем подложку…</p>}
      {tileStatus === 'error' && (
        <div className="map-preview-issue">
          <p className="profile-error" role="alert">Не удалось загрузить тайлы предпросмотра.</p>
          <button type="button" className="profile-button profile-button--quiet" onClick={() => {
            setTileStatus('loading')
            setTileAttempt((attempt) => attempt + 1)
          }}>Обновить подложку</button>
        </div>
      )}
      {places.state.status === 'loading' && <p role="status">Загружаем места…</p>}
      {places.state.status === 'error' && (
        <div className="map-preview-issue">
          <p className="profile-error" role="alert">Не удалось загрузить места мира.</p>
          <button type="button" className="profile-button profile-button--quiet" onClick={places.retry}>Обновить места</button>
        </div>
      )}
      {selected && <p role="status">{selected.name} · X {selected.x}, Z {selected.z}</p>}
      {outside > 0 && <p>Число опубликованных мест за границами подложки — {outside}.</p>}
      {error && <p className="profile-error" role="alert">{error}</p>}
      {active ? (
        <div className="profile-actions map-preview-actions">
          <p role="status">Эта версия карты включена.</p>
          <button type="button" className="profile-button" onClick={onOpenWorld}>Открыть карту</button>
        </div>
      ) : (
        <div className="profile-actions map-preview-actions">
          <button type="button" className="profile-button" onClick={onActivate}
            disabled={activating || tileStatus !== 'loaded' || places.state.status !== 'loaded'}>
            {activating ? 'Включаем карту…' : 'Включить эту карту'}
          </button>
          {activating && <p className="sr-only" role="status">Включаем карту…</p>}
        </div>
      )}
    </section>
  )
}

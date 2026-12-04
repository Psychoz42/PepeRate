import { useCallback, useEffect, useRef, useState } from 'react'
import { AccountMenu, type Session, type SessionUser } from './AccountMenu'
import { PointCard, pointKindLabels, type PointSummary } from './PointCard'
import { PointSubmissions, type PointView } from './PointSubmissions'
import type { EditSnapshot, PointBlock } from './pointSubmissionApi'
import { useApi } from './useApi'
import { WorldMap, type MapMetadata } from './WorldMap'

type World = {
  id: string
  name: string
}

const worldDescriptions: Record<string, string> = {
  mp1: 'Первый мир построек',
  mp2: 'Второй мир построек',
  mf: 'Мир ферм',
  tz: 'Торговая зона',
}

const noPoints: PointSummary[] = []

function MapMessage({ title, details, onRetry }: { title: string; details?: string; onRetry?: () => void }) {
  return (
    <div className="map-placeholder">
      <div className="map-message" role={onRetry ? 'alert' : 'status'}>
        <span className="map-message-symbol" aria-hidden="true" />
        <h2>{title}</h2>
        {details && <p>{details}</p>}
        {onRetry && <button className="retry" type="button" onClick={onRetry}>Повторить</button>}
      </div>
    </div>
  )
}

function WorldWorkspace({ world, user, pointsRefresh, onPick, onEdit }: {
  world: World
  user?: SessionUser | null
  pointsRefresh: number
  onPick: (worldId: string, block: PointBlock) => void
  onEdit: (pointId: string, snapshot: EditSnapshot) => void
}) {
  const baseUrl = `/api/v1/worlds/${encodeURIComponent(world.id)}`
  const mapResource = useApi<{ map: MapMetadata | null }>(`${baseUrl}/map`)
  const placesResource = useApi<{ points: PointSummary[] }>(`${baseUrl}/points`, pointsRefresh)
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [mobilePlacesOpen, setMobilePlacesOpen] = useState(false)
  const panel = useRef<HTMLElement>(null)
  const placeTrigger = useRef<HTMLElement | null>(null)
  const placesHeading = useRef<HTMLHeadingElement>(null)
  const mobilePlacesButton = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (mobilePlacesOpen) placesHeading.current?.focus({ preventScroll: true })
  }, [mobilePlacesOpen])

  const metadata = mapResource.state.status === 'loaded' ? mapResource.state.data.map : null
  const points = placesResource.state.status === 'loaded' ? placesResource.state.data.points : noPoints
  const selected = points.find((point) => point.id === selectedId) ?? null
  const panelOpen = selected !== null || mobilePlacesOpen

  const selectPoint = useCallback((point: PointSummary, trigger: HTMLElement | null) => {
    placeTrigger.current = trigger
    setMobilePlacesOpen(false)
    setSelectedId(point.id)
  }, [])

  function closePanel() {
    const trigger = placeTrigger.current
    const previousPoint = selected
    setSelectedId(null)
    setMobilePlacesOpen(false)
    requestAnimationFrame(() => {
      if (previousPoint) {
        const listButton = document.getElementById(`listed-place-${previousPoint.id}`)
        const focusTarget = trigger?.isConnected ? trigger : listButton
        focusTarget?.focus({ preventScroll: true })
        if (focusTarget && focusTarget === document.activeElement) return
      }
      mobilePlacesButton.current?.focus({ preventScroll: true })
    })
  }

  return (
    <main className="workspace">
      <aside
        id="world-panel"
        ref={panel}
        className={`world-panel${panelOpen ? ' world-panel--sheet' : ''}${selected ? ' world-panel--detail' : ''}`}
        aria-labelledby={selected ? 'active-place-title' : 'places-title'}
        onKeyDown={(event) => {
          if (panelOpen && event.key === 'Escape') closePanel()
        }}
      >
        {selected ? (
          <PointCard key={selected.id} selected={selected} world={world} onClose={closePanel}
            pointRefresh={pointsRefresh} user={user} onEdit={onEdit} />
        ) : (
          <>
            <div className="world-panel-header">
              <div className="world-panel-title">
                <h1>{world.name}</h1>
                <p>{worldDescriptions[world.id]}</p>
              </div>
              <button className="panel-dismiss mobile-dismiss" type="button" aria-label="Закрыть список мест"
                onClick={closePanel}>×</button>
            </div>
            <section className="places-catalog" aria-labelledby="places-title">
              <div className="places-heading">
                <h2 id="places-title" tabIndex={-1} ref={placesHeading}>Места</h2>
                {points.length > 0 && <span>{points.length}</span>}
              </div>
              {placesResource.state.status === 'loading' && <p className="empty-state" role="status">Загружаем места…</p>}
              {placesResource.state.status === 'error' && (
                <div className="places-error" role="alert">
                  <p>Не удалось загрузить места.</p>
                  <button type="button" className="retry" onClick={placesResource.retry}>Повторить</button>
                </div>
              )}
              {placesResource.state.status === 'loaded' && points.length === 0 && (
                <p className="empty-state">В этом мире пока нет опубликованных мест.</p>
              )}
              {points.length > 0 && (
                <ul className="places-list">
                  {points.map((point) => (
                    <li key={point.id}>
                      <button type="button" id={`listed-place-${point.id}`}
                        onClick={(event) => selectPoint(point, event.currentTarget)}>
                        <span className={`place-symbol place-symbol--${point.kind}`} aria-hidden="true" />
                        <span className="places-list-label">
                          <strong>{point.name}</strong>
                          <span>{pointKindLabels[point.kind]}</span>
                        </span>
                        <span className="list-chevron" aria-hidden="true" />
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </section>
            {metadata && (
              <div className="world-guide">
                <h2>Управление картой</h2>
                <p>Перетаскивайте карту и меняйте масштаб колесом мыши или кнопками + и −.</p>
                <p>Нажмите на блок, чтобы закрепить его координаты.</p>
              </div>
            )}
          </>
        )}
      </aside>
      <section className="map-frame" aria-label={`Карта мира ${world.name}`}>
        {mapResource.state.status === 'loading' && <MapMessage title="Загружаем карту…" />}
        {mapResource.state.status === 'error' && (
          <MapMessage title="Не удалось загрузить карту" onRetry={mapResource.retry} />
        )}
        {mapResource.state.status === 'loaded' && !metadata && (
          <MapMessage title="Карта пока не загружена" details="Выберите другой мир в верхней панели." />
        )}
        {metadata && (
          <WorldMap key={metadata.version} metadata={metadata} worldId={world.id} points={points}
            selected={selected} onSelect={selectPoint} onPick={onPick} panel={panel} />
        )}
      </section>
      <div className="mobile-places-bar" inert={panelOpen}>
        <span>{worldDescriptions[world.id]}</span>
        <button type="button" aria-controls="world-panel" aria-expanded={panelOpen}
          ref={mobilePlacesButton} onClick={() => setMobilePlacesOpen(true)}>
          Места {points.length > 0 && <span>{points.length}</span>}
        </button>
      </div>
    </main>
  )
}

export function App() {
  const { state, retry } = useApi<{ worlds: World[] }>('/api/v1/worlds')
  const [selectedId, setSelectedId] = useState<string>()
  const [session, setSession] = useState<Session | null>(null)
  const [pointView, setPointView] = useState<PointView>()
  const [pointsRefresh, setPointsRefresh] = useState(0)
  const [picked, setPicked] = useState<{ worldId: string; block: PointBlock }>()
  const worlds = state.status === 'loaded' ? state.data.worlds : []
  const selected = worlds.find((world) => world.id === selectedId) ?? worlds[0]

  const pickBlock = useCallback((worldId: string, block: PointBlock) => setPicked({ worldId, block }), [])

  return (
    <div className="atlas">
      <header className="topbar">
        <div className="brand">
          <a href="/">PepeRate</a>
          <span>Атлас PepeLand</span>
        </div>
        {worlds.length > 0 && (
          <nav className="world-nav" aria-label="Миры">
            <ul className="world-list">
              {worlds.map((world) => (
                <li key={world.id}>
                  <button
                    type="button"
                    aria-pressed={selected?.id === world.id}
                    onClick={() => {
                      if (world.id !== selected?.id) setPicked(undefined)
                      setSelectedId(world.id)
                    }}
                  >
                    {world.name}
                  </button>
                </li>
              ))}
            </ul>
          </nav>
        )}
        <AccountMenu session={session} onSession={setSession} onPointMenu={(mode) => setPointView({ mode })} />
      </header>
      {selected ? (
        <WorldWorkspace key={selected.id} world={selected} user={session?.user} pointsRefresh={pointsRefresh}
          onPick={pickBlock} onEdit={(pointId, snapshot) => setPointView({ mode: 'edit', pointId, snapshot })} />
      ) : (
        <main className="catalog-state">
          {state.status === 'loading' && <MapMessage title="Загружаем миры…" />}
          {state.status === 'error' && <MapMessage title="Не удалось загрузить миры" onRetry={retry} />}
          {state.status === 'loaded' && <MapMessage title="Список миров пуст" />}
        </main>
      )}
      {selected && session?.user && pointView && (
        <PointSubmissions key={session.user.discordId} initialView={pointView} user={session.user}
          worldId={selected.id} worlds={worlds} block={picked?.worldId === selected.id ? picked.block : undefined}
          onClose={() => setPointView(undefined)} onPublished={() => setPointsRefresh((revision) => revision + 1)} />
      )}
    </div>
  )
}

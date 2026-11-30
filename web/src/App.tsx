import { useEffect, useState } from 'react'
import { WorldMap, type MapMetadata } from './WorldMap'

type World = {
  id: string
  name: string
}

type WorldsResponse = {
  worlds: World[]
}

type WorldsState =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'loaded'; worlds: World[] }

type MapState =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'loaded'; map: MapMetadata | null }

const worldDescriptions: Record<string, string> = {
  mp1: 'Первый мир построек',
  mp2: 'Второй мир построек',
  mf: 'Мир ферм',
  tz: 'Торговая зона',
}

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

function WorldWorkspace({ world }: { world: World }) {
  const [state, setState] = useState<MapState>({ status: 'loading' })
  const [request, setRequest] = useState(0)

  useEffect(() => {
    const controller = new AbortController()

    async function loadMap() {
      try {
        const response = await fetch(`/api/v1/worlds/${encodeURIComponent(world.id)}/map`, {
          signal: controller.signal,
        })
        if (!response.ok) {
          throw new Error(`HTTP ${response.status}`)
        }
        const data: { map: MapMetadata | null } = await response.json()
        if (!controller.signal.aborted) {
          setState({ status: 'loaded', map: data.map })
        }
      } catch {
        if (!controller.signal.aborted) {
          setState({ status: 'error' })
        }
      }
    }

    void loadMap()
    return () => controller.abort()
  }, [request, world.id])

  const metadata = state.status === 'loaded' ? state.map : null

  function retry() {
    setState({ status: 'loading' })
    setRequest((previous) => previous + 1)
  }

  return (
    <main className="workspace">
      <aside className="world-panel" aria-label="Сведения о мире">
        <div className="world-panel-title">
          <h1>{world.name}</h1>
          <p>{worldDescriptions[world.id]}</p>
        </div>
        {metadata && (
          <div className="world-guide">
            <h2>Управление картой</h2>
            <p>Перетаскивайте карту. Меняйте масштаб колесом мыши или кнопками + и −.</p>
            <p>Нажмите на блок, чтобы закрепить его координаты.</p>
          </div>
        )}
      </aside>
      <section className="map-frame" aria-label={`Карта мира ${world.name}`}>
        {state.status === 'loading' && <MapMessage title="Загружаем карту…" />}
        {state.status === 'error' && <MapMessage title="Не удалось загрузить карту" onRetry={retry} />}
        {state.status === 'loaded' && !metadata && (
          <MapMessage title="Карта пока не загружена" details="Выберите другой мир в верхней панели." />
        )}
        {metadata && <WorldMap key={metadata.version} metadata={metadata} worldId={world.id} />}
      </section>
    </main>
  )
}

export function App() {
  const [state, setState] = useState<WorldsState>({ status: 'loading' })
  const [request, setRequest] = useState(0)
  const [selectedId, setSelectedId] = useState<string>()

  useEffect(() => {
    const controller = new AbortController()

    async function loadWorlds() {
      try {
        const response = await fetch('/api/v1/worlds', { signal: controller.signal })
        if (!response.ok) {
          throw new Error(`HTTP ${response.status}`)
        }
        const data: WorldsResponse = await response.json()
        if (!controller.signal.aborted) {
          setState({ status: 'loaded', worlds: data.worlds })
        }
      } catch {
        if (!controller.signal.aborted) {
          setState({ status: 'error' })
        }
      }
    }

    void loadWorlds()
    return () => controller.abort()
  }, [request])

  const worlds = state.status === 'loaded' ? state.worlds : []
  const selected = worlds.find((world) => world.id === selectedId) ?? worlds[0]

  function retry() {
    setState({ status: 'loading' })
    setRequest((previous) => previous + 1)
  }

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
                    onClick={() => setSelectedId(world.id)}
                  >
                    {world.name}
                  </button>
                </li>
              ))}
            </ul>
          </nav>
        )}
      </header>
      {selected ? (
        <WorldWorkspace key={selected.id} world={selected} />
      ) : (
        <main className="catalog-state">
          {state.status === 'loading' && <MapMessage title="Загружаем миры…" />}
          {state.status === 'error' && <MapMessage title="Не удалось загрузить миры" onRetry={retry} />}
          {state.status === 'loaded' && <MapMessage title="Список миров пуст" />}
        </main>
      )}
    </div>
  )
}

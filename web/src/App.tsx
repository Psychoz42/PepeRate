import { useEffect, useState } from 'react'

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
    <>
      <header className="topbar">
        <a className="brand" href="/">PepeRate</a>
      </header>
      <div className="workspace">
        <aside className="sidebar">
          <nav aria-label="Миры">
            <h2>Миры</h2>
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
        </aside>
        <main className="map-space">
          <div className="map-grid">
            {selected && (
              <div className="map-message">
                <h1>{selected.name}</h1>
                <p>Карта пока недоступна.</p>
              </div>
            )}
            {state.status === 'loading' && <p role="status">Загружаем миры…</p>}
            {state.status === 'error' && (
              <div className="map-message" role="alert">
                <p>Не удалось загрузить миры.</p>
                <button className="retry" type="button" onClick={retry}>Повторить</button>
              </div>
            )}
            {state.status === 'loaded' && !selected && <p>Список миров пуст.</p>}
          </div>
        </main>
      </div>
    </>
  )
}

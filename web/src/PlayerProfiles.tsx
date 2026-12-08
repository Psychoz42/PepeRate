import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { siteUrl } from './siteUrl'
import { useApi } from './useApi'
import './profiles.css'

export type ProfileView = 'me' | 'search'

export type PlayerProfile = {
  discordId: string
  discordUsername: string
  minecraftUsername: string
}

const profilesUrl = '/api/v1/profiles'
const minecraftUsernamePattern = /^[a-zA-Z0-9_]{3,16}$/
export const searchPattern = /^@?[a-zA-Z0-9_.]{1,32}$/

export function PlayerProfiles({ requestedView, onClose }: {
  requestedView: ProfileView | null
  onClose: () => void
}) {
  const me = useApi<{ profile: PlayerProfile | null }>(`${profilesUrl}/me`)
  const [savedProfile, setSavedProfile] = useState<PlayerProfile>()
  const [postponed, setPostponed] = useState(false)
  const profile = savedProfile ?? (me.state.status === 'loaded' ? me.state.data.profile : undefined)
  const view = requestedView ?? (!postponed && (profile === null || savedProfile) ? 'me' : null)

  function close() {
    setPostponed(true)
    onClose()
  }

  if (view === 'search') return <PlayerDirectory onClose={close} />
  if (view !== 'me') return null

  return (
    <ProfileDialog title={profile === null ? 'Настройте профиль' : 'Мой профиль'} onClose={close}>
      {profile && <ProfileSummary profile={profile} />}
      {profile === null && <ProfileSetup onSave={setSavedProfile} onPostpone={close} />}
      {profile === undefined && me.state.status === 'loading' && <p role="status">Загружаем профиль…</p>}
      {profile === undefined && me.state.status === 'error' && (
        <ProfileRetry message="Не удалось загрузить профиль." onRetry={me.retry} />
      )}
    </ProfileDialog>
  )
}

export function ProfileDialog({ title, onClose, children, className = '', closeDisabled = false }: {
  title: string
  onClose: () => void
  children: ReactNode
  className?: string
  closeDisabled?: boolean
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    element?.querySelector('input')?.focus()
    return () => element?.close()
  }, [])

  return (
    <dialog
      className={`profile-dialog ${className}`}
      aria-labelledby={titleId}
      ref={dialog}
      onCancel={(event) => { event.preventDefault(); if (!closeDisabled) onClose() }}
      onKeyDown={(event) => event.stopPropagation()}
    >
      <header className="profile-dialog-header">
        <h2 id={titleId}>{title}</h2>
        <button className="panel-dismiss" type="button" aria-label="Закрыть" disabled={closeDisabled}
          onClick={onClose}>×</button>
      </header>
      {children}
    </dialog>
  )
}

function ProfileSetup({ onSave, onPostpone }: { onSave: (profile: PlayerProfile) => void; onPostpone: () => void }) {
  const [username, setUsername] = useState('')
  const [previewUsername, setPreviewUsername] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const normalized = username.trim()
  const valid = minecraftUsernamePattern.test(normalized)
  const saveRequest = useRef<AbortController | null>(null)

  useEffect(() => {
    if (!valid) return
    const timer = window.setTimeout(() => setPreviewUsername(normalized), 350)
    return () => window.clearTimeout(timer)
  }, [normalized, valid])

  useEffect(() => () => saveRequest.current?.abort(), [])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!valid || saving) return
    const controller = new AbortController()
    saveRequest.current = controller
    setSaving(true)
    setError('')
    try {
      const response = await fetch(siteUrl(`${profilesUrl}/me`), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ minecraftUsername: normalized }),
        signal: controller.signal,
      })
      if (response.status === 401) {
        setError('Сессия истекла. Войдите снова через Discord.')
        return
      }
      if (!response.ok) throw new Error()
      const { profile }: { profile: PlayerProfile } = await response.json()
      if (!controller.signal.aborted) onSave(profile)
    } catch {
      if (!controller.signal.aborted) setError('Не удалось сохранить профиль. Попробуйте ещё раз.')
    } finally {
      if (!controller.signal.aborted) setSaving(false)
    }
  }

  return (
    <form className="profile-form" onSubmit={(event) => { void submit(event) }}>
      <p>Ник будет виден в профиле и поиске игроков. Ввод ника не подтверждает владение аккаунтом Minecraft.</p>
      <label htmlFor="minecraft-username">Ник Minecraft Java</label>
      <input id="minecraft-username" value={username} required disabled={saving}
        autoComplete="off" autoCapitalize="none" spellCheck={false} aria-describedby="minecraft-username-hint"
        onChange={(event) => setUsername(event.target.value)} />
      <p className="profile-hint" id="minecraft-username-hint">3–16 латинских букв, цифр или знаков подчёркивания.</p>
      {valid && previewUsername === normalized && <SkinPreview key={previewUsername} username={previewUsername} />}
      {error && <p className="profile-error" role="alert">{error}</p>}
      <div className="profile-actions">
        <button className="profile-button" type="submit" disabled={!valid || saving}>
          {saving ? 'Сохраняем…' : 'Сохранить профиль'}
        </button>
        <button className="profile-button profile-button--quiet" type="button" onClick={onPostpone}>Позже</button>
      </div>
    </form>
  )
}

type SkinState = { src: string; fallback: boolean } | 'error' | null

function SkinPreview({ username }: { username: string }) {
  const [state, setState] = useState<SkinState>(null)
  useEffect(() => {
    const controller = new AbortController()
    let src: string | undefined
    async function load() {
      const params = new URLSearchParams({ username })
      const response = await fetch(siteUrl(`${profilesUrl}/avatar?${params}`), { signal: controller.signal })
      if (!response.ok) throw new Error()
      const blob = await response.blob()
      if (controller.signal.aborted) return
      src = URL.createObjectURL(blob)
      setState({ src, fallback: response.headers.get('X-Avatar-Fallback') === 'true' })
    }
    load().catch(() => { if (!controller.signal.aborted) setState('error') })
    return () => {
      controller.abort()
      if (src) URL.revokeObjectURL(src)
    }
  }, [username])

  return (
    <div className="profile-skin">
      {state && state !== 'error'
        ? <img src={state.src} width={48} height={48} alt={state.fallback ? 'Стандартный аватар' : `Лицо скина ${username}`} />
        : <span className="profile-skin-placeholder" aria-hidden="true" />}
      {state === null && <span role="status">Загружаем скин…</span>}
      {state === 'error' && <span role="status">Превью недоступно.</span>}
      {state && state !== 'error' && state.fallback && <span role="status">Скин недоступен. Показываем стандартный аватар.</span>}
    </div>
  )
}

function ProfileNames({ profile }: { profile: PlayerProfile }) {
  return (
    <span className="profile-names">
      <strong>{profile.minecraftUsername}</strong>
      <span>@{profile.discordUsername}</span>
    </span>
  )
}

function ProfileSummary({ profile }: { profile: PlayerProfile }) {
  return (
    <div className="profile-summary">
      <ProfileNames profile={profile} />
      <SkinPreview key={profile.minecraftUsername} username={profile.minecraftUsername} />
    </div>
  )
}

function PlayerDirectory({ onClose }: { onClose: () => void }) {
  const [query, setQuery] = useState('')
  const [search, setSearch] = useState('')
  const [selectedId, setSelectedId] = useState('')
  const searchInput = useRef<HTMLInputElement>(null)
  const backButton = useRef<HTMLButtonElement>(null)
  const valid = searchPattern.test(query.trim())

  useEffect(() => {
    if (selectedId) backButton.current?.focus()
  }, [selectedId])

  return (
    <ProfileDialog title={selectedId ? 'Профиль игрока' : 'Поиск игроков'} onClose={onClose}>
      <div hidden={Boolean(selectedId)}>
        <form className="profile-form" onSubmit={(event) => {
          event.preventDefault()
          if (valid) setSearch(query.trim())
        }}>
          <label htmlFor="profile-search">Ник Minecraft или @ник Discord</label>
          <div className="profile-search-row">
            <input id="profile-search" type="search" value={query} required autoComplete="off" spellCheck={false}
              ref={searchInput} onChange={(event) => setQuery(event.target.value)} />
            <button type="submit" className="profile-button" disabled={!valid}>Найти</button>
          </div>
        </form>
        {search && <PlayerResults key={search} query={search} onSelect={(profile) => setSelectedId(profile.discordId)} />}
      </div>
      {selectedId && (
        <div className="profile-selection">
          <button type="button" className="profile-button" ref={backButton}
            onClick={() => { setSelectedId(''); requestAnimationFrame(() => searchInput.current?.focus()) }}>
            К результатам
          </button>
          <SelectedPlayer key={selectedId} discordId={selectedId} />
        </div>
      )}
    </ProfileDialog>
  )
}

export function PlayerResults({ query, onSelect, excludeIds = [] }: {
  query: string
  onSelect: (profile: PlayerProfile) => void
  excludeIds?: string[]
}) {
  const results = useApi<{ profiles: PlayerProfile[] }>(`${profilesUrl}?${new URLSearchParams({ q: query })}`)
  if (results.state.status === 'error') {
    return <ProfileRetry message="Не удалось найти игроков." onRetry={results.retry} />
  }
  if (results.state.status === 'loading') return <p role="status">Ищем игроков…</p>
  if (!results.state.data.profiles.length) return <p role="status">Игроки не найдены.</p>
  return (
    <ul className="profile-results" aria-label="Найденные игроки">
      {results.state.data.profiles.map((profile) => (
        <li key={profile.discordId}>
          <button type="button" disabled={excludeIds.includes(profile.discordId)} onClick={() => onSelect(profile)}>
            <ProfileNames profile={profile} />
          </button>
        </li>
      ))}
    </ul>
  )
}

function SelectedPlayer({ discordId }: { discordId: string }) {
  const player = useApi<{ profile: PlayerProfile }>(`${profilesUrl}/${encodeURIComponent(discordId)}`)
  if (player.state.status === 'error') {
    return <ProfileRetry message="Не удалось открыть профиль." onRetry={player.retry} />
  }
  if (player.state.status === 'loading') return <p role="status">Загружаем профиль…</p>
  return <ProfileSummary profile={player.state.data.profile} />
}

function ProfileRetry({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <div className="profile-retry">
      <p role="alert">{message}</p>
      <button type="button" className="profile-button" onClick={onRetry}>Повторить</button>
    </div>
  )
}

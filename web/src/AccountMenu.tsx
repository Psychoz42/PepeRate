import { useCallback, useEffect, useRef, useState } from 'react'
import { PlayerProfiles, type ProfileView } from './PlayerProfiles'
import type { PointMenuView } from './PointSubmissions'
import { discordLoginUrl } from './reviewApi'
import { siteUrl } from './siteUrl'
import './account.css'

export type SessionUser = {
  discordId: string
  username: string
  isPlayer: boolean
  isAdmin: boolean
  roleStatus: 'confirmed' | 'absent' | 'unavailable' | 'stale'
  nextRoleCheckAt: string
}

export type Session = { loginAvailable: boolean; user: SessionUser | null }

const callbackErrors: Record<string, string> = {
  denied: 'Вы отменили вход через Discord.',
  invalid: 'Ссылка входа устарела. Начните вход заново.',
  unavailable: 'Не удалось войти через Discord. Попробуйте позже.',
}

const roleLabels = {
  confirmed: 'Роль игрока PWGood подтверждена',
  absent: 'Роли игрока PWGood нет',
  unavailable: 'Discord временно не подтвердил роль',
  stale: 'Требуется новая проверка роли',
}

export function AccountMenu({ session, onSession, onPointMenu, onReviewMenu, onMapMenu }: {
  session: Session | null
  onSession: (session: Session) => void
  onPointMenu: (view: PointMenuView) => void
  onReviewMenu: () => void
  onMapMenu: () => void
}) {
  const [open, setOpen] = useState(false)
  const [profileRequest, setProfileRequest] = useState<{ discordId: string; view: ProfileView } | null>(null)
  const [busy, setBusy] = useState(false)
  const [now, setNow] = useState(Date.now)
  const [notice, setNotice] = useState(() => {
    const code = new URLSearchParams(location.search).get('auth')
    return code && Object.hasOwn(callbackErrors, code) ? callbackErrors[code] : ''
  })
  const menu = useRef<HTMLDivElement>(null)
  const toggle = useRef<HTMLButtonElement>(null)
  const load = useCallback(async (signal?: AbortSignal) => {
    const response = await fetch(siteUrl('/api/v1/auth/session'), { signal, cache: 'no-store' })
    if (!response.ok) throw new Error()
    const result: Session = await response.json()
    if (!signal?.aborted) { onSession(result); setNow(Date.now()) }
  }, [onSession])

  useEffect(() => {
    const url = new URL(location.href)
    if (url.searchParams.has('auth')) {
      url.searchParams.delete('auth')
      history.replaceState(null, '', url.pathname + url.search + url.hash)
    }
    const controller = new AbortController()
    const update = () => {
      if (document.visibilityState === 'hidden') return
      load(controller.signal).catch(() => {
        if (!controller.signal.aborted) setNotice('Не удалось загрузить данные входа.')
      })
    }
    update()
    document.addEventListener('visibilitychange', update)
    return () => { controller.abort(); document.removeEventListener('visibilitychange', update) }
  }, [load])

  useEffect(() => {
    if (!open) return
    const dismiss = (e: PointerEvent) => {
      if (e.target instanceof Node && !menu.current?.contains(e.target)) setOpen(false)
    }
    document.addEventListener('pointerdown', dismiss)
    return () => document.removeEventListener('pointerdown', dismiss)
  }, [open])

  const user = session?.user
  const canRecheck = !!user && user.roleStatus !== 'confirmed'
  const next = canRecheck ? Date.parse(user.nextRoleCheckAt) : 0
  const seconds = Math.max(0, Math.ceil((next - now) / 1000))
  useEffect(() => {
    if (!open || !seconds) return
    const timer = window.setTimeout(() => setNow(Date.now()), 1000)
    return () => clearTimeout(timer)
  }, [open, seconds, now])

  async function act(action: 'logout' | 'role/recheck') {
    setBusy(true)
    setNotice('')
    try {
      const response = await fetch(siteUrl(`/api/v1/auth/${action}`), { method: 'POST' })
      if (response.status === 401) setNotice('Сессия истекла. Войдите снова.')
      else if (response.status === 429) setNotice('Подождите до следующей проверки.')
      else if (!response.ok) setNotice(action === 'logout' ? 'Не удалось выйти. Попробуйте ещё раз.' : 'Не удалось проверить роль. Попробуйте позже.')
      else if (action === 'logout') setOpen(false)
      await load()
    } catch { setNotice('Нет связи с сайтом. Попробуйте ещё раз.') }
    finally { setBusy(false) }
  }

  function showProfile(view: ProfileView) {
    if (!user) return
    setOpen(false)
    setProfileRequest({ discordId: user.discordId, view })
  }

  function showPoints(view: PointMenuView) {
    setOpen(false)
    toggle.current?.focus()
    onPointMenu(view)
  }

  function showAdminDialog(openDialog: () => void) {
    setOpen(false)
    toggle.current?.focus()
    openDialog()
  }

  if (!session?.loginAvailable && !notice) return null
  return (
    <div className="account-menu" ref={menu} onKeyDown={e => {
      if (e.key === 'Escape') { setOpen(false); setNotice(''); toggle.current?.focus() }
    }}>
      {user ? (
        <button className="account-trigger" type="button" ref={toggle} aria-expanded={open}
          onClick={() => { setOpen(!open); setNow(Date.now()); if (!open) load().catch(() => setNotice('Нет связи с сайтом.')) }}>
          @{user.username}
        </button>
      ) : session?.loginAvailable && <a className="account-trigger" href={discordLoginUrl}>Войти через Discord</a>}
      {((open && user) || notice) && <div className="account-panel">
        {open && user && <>
          <strong>@{user.username}</strong>
          <p>{roleLabels[user.roleStatus]}</p>
          {user.isAdmin && <p>Администратор сайта</p>}
          <button type="button" aria-haspopup="dialog" onClick={() => showProfile('me')}>Мой профиль</button>
          <button type="button" aria-haspopup="dialog" onClick={() => showProfile('search')}>Поиск игроков</button>
          {user.isPlayer && (
            <button type="button" aria-haspopup="dialog" onClick={() => showPoints('create')}>Предложить место</button>
          )}
          <button type="button" aria-haspopup="dialog" onClick={() => showPoints('mine')}>Мои заявки</button>
          {user.isAdmin && <>
            <button type="button" aria-haspopup="dialog" onClick={() => showPoints('adminCreate')}>Создать точку</button>
            <button type="button" aria-haspopup="dialog" onClick={() => showPoints('moderation')}>Модерация точек</button>
            <button type="button" aria-haspopup="dialog" onClick={() => showAdminDialog(onReviewMenu)}>
              Модерация отзывов
            </button>
            <button type="button" aria-haspopup="dialog" onClick={() => showAdminDialog(onMapMenu)}>
              Управление картами
            </button>
          </>}
          {canRecheck && <button type="button" disabled={busy || seconds > 0} onClick={() => act('role/recheck')}>
            {seconds > 0 ? `Проверить через ${seconds} с` : 'Проверить роль'}
          </button>}
          <button type="button" disabled={busy} onClick={() => act('logout')}>Выйти</button>
        </>}
        {notice && <div role="status"><p>{notice}</p>
          <button type="button" onClick={() => setNotice('')}>Закрыть</button></div>}
      </div>}
      {user && (
        <PlayerProfiles key={user.discordId}
          requestedView={profileRequest?.discordId === user.discordId ? profileRequest.view : null}
          onClose={() => {
            setOpen(false)
            setProfileRequest(null)
            requestAnimationFrame(() => { toggle.current?.focus() })
          }}
        />
      )}
    </div>
  )
}

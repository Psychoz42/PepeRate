import { useEffect, useState } from 'react'
import { siteUrl } from './siteUrl'

type ApiState<T> =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'loaded'; data: T }

export function useApi<T>(url: string, refresh = 0) {
  const [state, setState] = useState<ApiState<T>>({ status: 'loading' })
  const [request, setRequest] = useState(0)

  useEffect(() => {
    const controller = new AbortController()

    async function load() {
      try {
        const response = await fetch(siteUrl(url), { signal: controller.signal })
        if (!response.ok) throw new Error(`HTTP ${response.status}`)
        const data: T = await response.json()
        if (!controller.signal.aborted) setState({ status: 'loaded', data })
      } catch {
        if (!controller.signal.aborted) setState({ status: 'error' })
      }
    }

    void load()
    return () => controller.abort()
  }, [refresh, request, url])

  function retry() {
    setState({ status: 'loading' })
    setRequest((previous) => previous + 1)
  }

  return { state, retry }
}

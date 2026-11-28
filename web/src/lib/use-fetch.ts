import { useCallback, useEffect, useState } from 'react'
import { api } from './api'

/** Minimal GET hook: returns data, error, loading and a reload function. */
export function useFetch<T>(path: string | null) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<string>()
  const [loading, setLoading] = useState(!!path)

  const reload = useCallback(() => {
    if (!path) return
    setLoading(true)
    api<T>(path)
      .then((d) => { setData(d); setError(undefined) })
      .catch((e: Error) => setError(e.message))
      .finally(() => setLoading(false))
  }, [path])

  useEffect(reload, [reload])
  return { data, error, loading, reload }
}

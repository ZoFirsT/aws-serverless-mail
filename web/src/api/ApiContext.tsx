import { createContext, type ReactNode, useContext } from 'react'
import type { ApiClient } from './client'

const ApiContext = createContext<ApiClient | undefined>(undefined)

export function ApiProvider({ api, children }: { api: ApiClient; children: ReactNode }) {
  return <ApiContext.Provider value={api}>{children}</ApiContext.Provider>
}

// eslint-disable-next-line react/only-export-components -- the hook belongs with its provider
export function useApi(): ApiClient {
  const api = useContext(ApiContext)
  if (!api) {
    throw new Error('useApi needs an ApiProvider')
  }
  return api
}

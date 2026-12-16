/** Where the reader is: a folder, optionally a search in it (#23), and optionally an open message. */
export interface Route {
  readonly folder: string
  readonly uid?: number
  readonly query?: string
}

export const DEFAULT_FOLDER = 'inbox'
const MAIL_PREFIX = '/mail/'
const UID_PATTERN = /^[1-9]\d*$/
/** fetch would resolve these as path segments, so they never name a folder. */
const DOT_SEGMENTS = new Set(['.', '..'])

function decodeFolder(part: string | undefined): string | undefined {
  if (!part) {
    return undefined
  }
  try {
    const folder = decodeURIComponent(part)
    return DOT_SEGMENTS.has(folder) ? undefined : folder
  } catch {
    // A malformed escape in a pasted link: fall back rather than crash.
    return undefined
  }
}

export function parseRoute(pathname: string, search = ''): Route {
  if (!pathname.startsWith(MAIL_PREFIX)) {
    return { folder: DEFAULT_FOLDER }
  }
  const [folderPart, uidPart] = pathname.slice(MAIL_PREFIX.length).split('/')
  const folder = decodeFolder(folderPart)
  if (folder === undefined) {
    return { folder: DEFAULT_FOLDER }
  }
  const query = new URLSearchParams(search).get('q')?.trim()
  return {
    folder,
    ...(uidPart && UID_PATTERN.test(uidPart) ? { uid: Number(uidPart) } : {}),
    ...(query ? { query } : {}),
  }
}

export function formatRoute(route: Route): string {
  const folder = `${MAIL_PREFIX}${encodeURIComponent(route.folder)}`
  const path = route.uid === undefined ? folder : `${folder}/${route.uid}`
  return route.query ? `${path}?${new URLSearchParams({ q: route.query })}` : path
}

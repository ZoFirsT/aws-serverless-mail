/** Where the reader is: a folder, and optionally an open message. */
export interface Route {
  readonly folder: string
  readonly uid?: number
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

export function parseRoute(pathname: string): Route {
  if (!pathname.startsWith(MAIL_PREFIX)) {
    return { folder: DEFAULT_FOLDER }
  }
  const [folderPart, uidPart] = pathname.slice(MAIL_PREFIX.length).split('/')
  const folder = decodeFolder(folderPart)
  if (folder === undefined) {
    return { folder: DEFAULT_FOLDER }
  }
  return uidPart && UID_PATTERN.test(uidPart) ? { folder, uid: Number(uidPart) } : { folder }
}

export function formatRoute(route: Route): string {
  const folder = `${MAIL_PREFIX}${encodeURIComponent(route.folder)}`
  return route.uid === undefined ? folder : `${folder}/${route.uid}`
}

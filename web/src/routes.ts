/** Where the reader is: a folder, and optionally an open message. */
export interface Route {
  readonly folder: string
  readonly uid?: number
}

export const DEFAULT_FOLDER = 'inbox'
const MAIL_PREFIX = '/mail/'

export function parseRoute(pathname: string): Route {
  if (!pathname.startsWith(MAIL_PREFIX)) {
    return { folder: DEFAULT_FOLDER }
  }
  const [folderPart, uidPart] = pathname.slice(MAIL_PREFIX.length).split('/')
  const folder = folderPart ? decodeURIComponent(folderPart) : DEFAULT_FOLDER
  const uid = Number(uidPart)
  return Number.isInteger(uid) && uid > 0 ? { folder, uid } : { folder }
}

export function formatRoute(route: Route): string {
  const folder = `${MAIL_PREFIX}${encodeURIComponent(route.folder)}`
  return route.uid === undefined ? folder : `${folder}/${route.uid}`
}

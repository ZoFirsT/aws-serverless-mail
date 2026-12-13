/**
 * Starts a download from a presigned link. The object is served as an
 * attachment, so the page stays where it is.
 */
export function openDownload(url: string): void {
  window.location.assign(url)
}

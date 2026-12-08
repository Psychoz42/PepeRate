const siteRoot = new URL('./', document.baseURI).pathname

export function siteUrl(url: string) {
  return url.startsWith('/') && !url.startsWith('//') ? siteRoot + url.slice(1) : url
}

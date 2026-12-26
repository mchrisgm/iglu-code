/**
 * Copies text. Browsers give navigator.clipboard to pages with HTTPS only; at
 * home, where Iglu may have none, the older copy command does it.
 */
export async function copyText(text: string): Promise<void> {
  if (navigator.clipboard) return navigator.clipboard.writeText(text)
  const put = (e: ClipboardEvent) => {
    e.clipboardData?.setData('text/plain', text)
    e.preventDefault()
  }
  document.addEventListener('copy', put)
  try {
    if (!document.execCommand('copy')) throw new Error('the browser did not copy')
  } finally {
    document.removeEventListener('copy', put)
  }
}

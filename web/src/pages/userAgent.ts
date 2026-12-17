const browsers: [RegExp, string][] = [
  // Order matters: Edge also says Chrome, and Chrome also says Safari.
  [/\bEdg(e|A|iOS)?\//, 'Edge'],
  [/\bFirefox\//, 'Firefox'],
  [/(Chrome|CriOS)\//, 'Chrome'], // no \b: headless Chrome says "HeadlessChrome/"
  [/\bSafari\//, 'Safari'],
]

const systems: [RegExp, string][] = [
  // Order matters: iPhone and iPad also say Mac OS X, and Android says Linux.
  [/\biPhone\b/, 'iPhone'],
  [/\biPad\b/, 'iPad'],
  [/\bAndroid\b/, 'Android'],
  [/\bWindows\b/, 'Windows'],
  [/\bMac OS X\b/, 'macOS'],
  [/\bLinux\b/, 'Linux'],
]

/**
 * A short name for a browser from its User-Agent, such as "Firefox on
 * Windows". The words come from the fixed lists above, so nothing the browser
 * sent is ever echoed.
 */
export function describeUserAgent(userAgent: string): string {
  const browser = browsers.find(([pattern]) => pattern.test(userAgent))?.[1] ?? 'Unknown browser'
  const system = systems.find(([pattern]) => pattern.test(userAgent))?.[1]
  return system ? `${browser} on ${system}` : browser
}

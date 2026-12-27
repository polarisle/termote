// 语法高亮工具：hljs 块级高亮 + 跨行 span 重平衡（diff 按行着色用）。
import hljs from 'highlight.js/lib/common'

// 扩展名 → hljs 语言；未命中回退纯文本。
const EXT_LANG: Record<string, string> = {
  ts: 'typescript', tsx: 'typescript', mts: 'typescript',
  js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript',
  go: 'go', py: 'python', rb: 'ruby', php: 'php', java: 'java',
  kt: 'kotlin', kts: 'kotlin', swift: 'swift', rs: 'rust',
  c: 'c', h: 'c', cpp: 'cpp', cc: 'cpp', hpp: 'cpp', cxx: 'cpp',
  cs: 'csharp', m: 'objc', scala: 'scala',
  sh: 'bash', bash: 'bash', zsh: 'bash', fish: 'bash',
  json: 'json', yaml: 'yaml', yml: 'yaml', toml: 'ini', ini: 'ini',
  md: 'markdown', markdown: 'markdown', sql: 'sql', graphql: 'graphql',
  gql: 'graphql', proto: 'protobuf', css: 'css', scss: 'scss', less: 'less',
  html: 'xml', xml: 'xml', vue: 'xml', svg: 'xml', astro: 'xml',
  dockerfile: 'dockerfile', makefile: 'makefile', mk: 'makefile',
  lua: 'lua', pl: 'perl', ex: 'elixir', exs: 'elixir', hs: 'haskell',
}

export function langForPath(path: string): string {
  const file = path.split('/').pop() ?? ''
  const lower = file.toLowerCase()
  if (lower === 'dockerfile' || lower.startsWith('dockerfile.')) return 'dockerfile'
  if (lower === 'makefile') return 'makefile'
  const ext = file.includes('.') ? file.split('.').pop()! : ''
  return EXT_LANG[ext] ?? ''
}

/** 高亮一段代码；语言未知或失败时返回纯文本（已转义）。 */
export function highlightCode(code: string, lang: string): string {
  if (lang && hljs.getLanguage(lang)) {
    try {
      return hljs.highlight(code, { language: lang, ignoreIllegals: true }).value
    } catch {
      /* fall through */
    }
  }
  return escapeHtml(code)
}

export function escapeHtml(s: string): string {
  return s
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
}

/**
 * 把 hljs 的整块 HTML 按行拆开：hljs 的 <span> 可能跨行（多行字符串、
 * 块注释），拆行时在行尾闭合、下一行重开，保证每行都是完整 HTML。
 */
export function splitHighlightedLines(html: string): string[] {
  const lines: string[] = []
  let current = ''
  const open: string[] = []
  const tagRe = /<span class="[^"]*">|<\/span>|\n/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = tagRe.exec(html))) {
    current += html.slice(last, m.index)
    last = m.index + m[0].length
    if (m[0] === '\n') {
      for (let i = open.length - 1; i >= 0; i--) current += '</span>'
      lines.push(current)
      current = open.join('')
    } else if (m[0] === '</span>') {
      open.pop()
      current += m[0]
    } else {
      open.push(m[0])
      current += m[0]
    }
  }
  current += html.slice(last)
  for (let i = open.length - 1; i >= 0; i--) current += '</span>'
  lines.push(current)
  return lines
}

/** 便捷：高亮并按行拆分。 */
export function highlightLines(code: string, lang: string): string[] {
  return splitHighlightedLines(highlightCode(code, lang))
}

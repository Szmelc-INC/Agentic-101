// Pure helpers: no `$`, so the test file can import them directly.

export type Options = {
  rows: number
  maxEntries: number
  includeFinal: boolean
  includeSubagents: boolean
  startHidden: boolean
  showButtons: boolean
  /** Engine keybinding actions whose chords press the strip's buttons from the prompt. */
  actions: { prev?: string; next?: string; live?: string }
  colors: { accent: string; live: string; muted: string }
}

const num = (v: unknown, d: number, lo: number, hi: number): number => {
  const n = typeof v === 'number' ? v : typeof v === 'string' ? Number(v) : NaN
  return Number.isFinite(n) ? Math.min(hi, Math.max(lo, Math.round(n))) : d
}
const bool = (v: unknown, d: boolean): boolean => (typeof v === 'boolean' ? v : d)
const str = (v: unknown, d: string): string => (typeof v === 'string' ? v : d)
const color = (v: unknown, d: string): string => {
  const s = str(v, d).trim()
  return /^#[0-9a-fA-F]{6}$/.test(s) || /^[a-zA-Z]+$/.test(s) ? s : d
}

/**
 * Engine actions that have no handler mounted at an idle prompt, so a chord
 * bound to one reaches a plugin Button naming it. The engine refuses a whole
 * tree that names an unknown action, so anything else is dropped.
 */
export const SAFE_ACTIONS = [
  'app:diffFileListUp', // ctrl+up / alt+up by default
  'app:diffFileListDown', // ctrl+down / alt+down by default
  'app:toggleDiffPreSession', // unbound: bind a chord in keybindings.json
  'app:toggleDiffNoiseFilter', // unbound
  'app:cycleDiffBase', // ctrl+x b (DiffPanel)
  'pane:next', // unbound
  'pane:previous', // unbound
  'diff:back', // unbound
] as const

function action(v: unknown, d: string): string | undefined {
  const s = str(v, d).trim()
  if (!s || s === 'none') return undefined
  return (SAFE_ACTIONS as readonly string[]).includes(s) ? s : d
}

/** Reads the manifest's userConfig values, falling back to safe defaults. */
export function readOptions(raw: unknown): Options {
  const o = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
  return {
    rows: num(o.rows, 3, 1, 12),
    maxEntries: num(o.max_entries, 500, 20, 5000),
    includeFinal: bool(o.include_final, true),
    includeSubagents: bool(o.include_subagents, false),
    startHidden: bool(o.start_hidden, false),
    showButtons: bool(o.show_buttons, true),
    actions: {
      prev: action(o.action_prev, 'app:diffFileListUp'),
      next: action(o.action_next, 'app:diffFileListDown'),
      live: action(o.action_live, 'app:toggleDiffPreSession'),
    },
    colors: {
      accent: color(o.color_accent, '#1f8a8a'),
      live: color(o.color_live, '#7fffd4'),
      muted: color(o.color_muted, '#c0c0c0'),
    },
  }
}

/** Light markdown cleanup so narration reads as prose in one strip. */
export function clean(text: string): string {
  return text
    .replace(/```[\s\S]*?```/g, ' ⟨code⟩ ')
    .replace(/\*\*(.+?)\*\*/g, '$1')
    .replace(/(^|\s)[*_](\S.*?\S|\S)[*_](?=\s|$|[.,;:!?])/g, '$1$2')
    .replace(/^\s{0,3}#{1,6}\s+/gm, '')
    .replace(/^\s*[-*]\s+/gm, '• ')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/[ \t]+/g, ' ')
    .replace(/\n{2,}/g, '\n')
    .trim()
}

/** Word-wraps to `width` cells, hard-splitting words longer than a line. */
export function wrap(text: string, width: number): string[] {
  const w = Math.max(8, Math.floor(width))
  const out: string[] = []
  for (const para of text.split('\n')) {
    let line = ''
    for (let word of para.split(' ')) {
      if (!word) continue
      while (word.length > w) {
        if (line) {
          out.push(line)
          line = ''
        }
        out.push(word.slice(0, w))
        word = word.slice(w)
      }
      if (!line) line = word
      else if (line.length + 1 + word.length <= w) line += ' ' + word
      else {
        out.push(line)
        line = word
      }
    }
    out.push(line)
  }
  while (out.length > 1 && out[out.length - 1] === '') out.pop()
  return out
}

/** Exactly `rows` lines: cut with an ellipsis, or padded with blanks. */
export function fit(lines: string[], rows: number, width: number): string[] {
  if (lines.length > rows) {
    const cut = lines.slice(0, rows)
    const last = cut[rows - 1] ?? ''
    cut[rows - 1] = (last.length >= width - 1 ? last.slice(0, Math.max(0, width - 2)) : last) + ' …'
    return cut
  }
  return [...lines, ...Array(rows - lines.length).fill('')]
}

export function hhmmss(ms: number): string {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

export function toolsLabel(tools: string[], max = 3): string {
  if (!tools.length) return ''
  const uniq = [...new Set(tools)]
  const head = uniq.slice(0, max).join(' · ')
  return uniq.length > max ? `${head} +${uniq.length - max}` : head
}

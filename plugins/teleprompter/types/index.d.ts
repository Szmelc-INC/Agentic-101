export type EntryKind = 'note' | 'final' | 'past'

export type Entry = {
  /** Monotonic id; the cursor points at an id, so trimming never shifts it. */
  id: number
  /** Clock ms when recorded; 0 for entries backfilled from the transcript. */
  at: number
  text: string
  /** Tools the same model step called right after the text. */
  tools: string[]
  kind: EntryKind
  agent?: string
}

declare module 'claude-code' {
  interface PluginState {
    teleprompter: {
      entries: Shaped<Entry[]>
      /** Id of the entry on screen; -1 follows the newest (LIVE). */
      cursor: number
      hidden: boolean
      expanded: boolean
      /** The session the entries belong to; another id (after /clear or a resume) starts over. */
      sid: string
      /** True while the current model step has an entry that its tool calls attach to. */
      attach: boolean
    }
  }
}

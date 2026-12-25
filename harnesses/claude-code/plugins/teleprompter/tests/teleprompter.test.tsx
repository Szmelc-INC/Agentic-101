import { expect, test } from 'claude-code/testing'

import { clean, fit, readOptions, wrap } from '../hooks/lib'

const BAND = {
  plugin: 'teleprompter',
  component: 'AbovePrompt',
  props: {
    hasSurvey: false,
    isCollapsed: false,
    isWorking: false,
    maxRows: 12,
    bodyColumns: 110,
    scroll: { offset: 0, bodyRows: 12 },
    view: {},
  },
} as const


// The engine's side: everything the mod calls on `$` that no plugin answers.
function engine(on: any, past: unknown[] = [], env: Record<string, string> = {}, sess = { id: 'session-1', past }) {
  let now = 1_765_280_000_000
  const store = new Map<string, unknown>()
  on('command.register', () => ({ value: { command: 'tele' } }))
  on('session.start', (_: unknown, e: { cwd: string }) => ({ cwd: e.cwd }))
  on('session.end', (_: unknown, e: { sessionId: string }) => ({ sessionId: e.sessionId }))
  on('session.id', () => ({ value: sess.id }))
  on('session.messages', () => ({ value: sess.past }))
  on('clock.now', () => ({ value: (now += 1000) }))
  on('store.get', (_: unknown, e: { key: string }) => ({ value: store.get(e.key) }))
  on('store.set', (_: unknown, e: { key: string; value: unknown }) => {
    store.set(e.key, e.value)
    return { value: undefined }
  })
  on('ui.open', () => ({ value: { isPlaced: true } }))
  on('env.get', (_: unknown, e: { name: string }) => ({ value: env[e.name] }))
  // Each step answers with the next scripted response.
  const script: { answer: string; tools: string[] }[] = []
  on('turn.step', async function* (_: unknown, e: { turnId: string; index: number }) {
    const s = script.shift() ?? { answer: '', tools: [] }
    return {
      turnId: e.turnId,
      index: e.index,
      answer: s.answer,
      toolUses: s.tools.map((name, i) => ({ id: `t${i}`, name, input: {} })),
      stopReason: s.tools.length ? 'tool_use' : 'end_turn',
      usage: null,
    }
  })
  return script
}

async function runStep($: any, i: number) {
  const s = $.turn.step({ turnId: 'turn-1', index: i, model: 'test', messageCount: 1 })
  for await (const _ of s) {
    // drain
  }
  return s.result
}

test('lib: options, wrap, fit, clean', async () => {
  expect(readOptions({}).actions).toEqual({ prev: 'app:diffFileListUp', next: 'app:diffFileListDown', live: 'app:toggleDiffPreSession' })
  // An unknown action would make the engine refuse the whole strip: fall back.
  expect(readOptions({ action_prev: 'bogus:thing', action_live: 'none' }).actions).toEqual({ prev: 'app:diffFileListUp', next: 'app:diffFileListDown', live: undefined })
  expect(readOptions({ rows: 99, color_accent: 'not a color' }).rows).toBe(12)
  expect(readOptions({ color_accent: 'nope;' }).colors.accent).toBe('#1f8a8a')
  expect(wrap('aaa bbb ccc ddd', 8)).toEqual(['aaa bbb', 'ccc ddd'])
  expect(fit(['a', 'b', 'c'], 2, 20)).toEqual(['a', 'b …'])
  expect(fit(['a'], 3, 20)).toEqual(['a', '', ''])
  expect(clean('**Bold** and [link](http://x) `code`')).toBe('Bold and link `code`')
})

test('narration lands in the strip; stepping back holds the view', async ($, on) => {
  const script = engine(on)
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })

  script.push(
    { answer: 'First I read the config.', tools: ['Read'] },
    { answer: 'Now I **patch** the parser.', tools: ['Edit', 'Bash'] },
    { answer: '', tools: ['Bash'] }, // silent step: no entry
  )
  await runStep($, 0)
  await runStep($, 1)
  await runStep($, 2)

  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })
  expect((await ui.find({ type: 'Text', text: /LIVE/ }))?.text).toBe(' LIVE ')
  expect((await ui.find({ type: 'Text', text: /2\/2/ }))?.text).toBe(' 2/2')
  expect((await ui.find({ type: 'Text', text: /patch the parser/ }))?.text).toBe('Now I patch the parser.')
  expect((await ui.find({ type: 'Text', text: /→/ }))?.text).toBe(' → Edit · Bash')

  // The buttons carry engine actions, so ctrl+up / ctrl+down press them from the prompt.
  expect((await ui.find({ type: 'Button', key: 'tp-k' }))?.props.action).toBe('app:diffFileListUp')
  expect((await ui.find({ type: 'Button', key: 'tp-j' }))?.props.action).toBe('app:diffFileListDown')

  // k: one back → HOLD on entry 1, newer counter shows.
  await ui.press({ key: 'tp-k' })
  expect(await ui.find({ type: 'Text', text: /HOLD/ })).toBeDefined()
  expect((await ui.find({ type: 'Text', text: /1\/2/ }))?.text).toBe(' 1/2')
  expect((await ui.find({ type: 'Text', text: /newer/ }))?.text).toBe('  +1 newer')

  // New narration arrives while held: the view must NOT move.
  script.push({ answer: 'Running the tests.', tools: ['Bash'] })
  await runStep($, 3)
  expect((await ui.find({ type: 'Text', text: /1\/3/ }))?.text).toBe(' 1/3')
  expect((await ui.find({ type: 'Text', text: /newer/ }))?.text).toBe('  +2 newer')
  expect(await ui.find({ type: 'Text', text: /read the config/ })).toBeDefined()

  // g: back to LIVE on the newest.
  await ui.press({ key: 'tp-g' })
  expect((await ui.find({ type: 'Text', text: /3\/3/ }))?.text).toBe(' 3/3')
  expect(await ui.find({ type: 'Text', text: /Running the tests/ })).toBeDefined()
  await ui.unmount()
})

test('the strip keeps a fixed height', async ($, on) => {
  const script = engine(on)
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  script.push({ answer: 'short', tools: ['Read'] })
  await runStep($, 0)
  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })
  // 3 text rows by default, each starting with the bar glyph.
  expect((await ui.findAll({ type: 'Text', text: /^▍$/ })).length).toBe(3)
  await ui.unmount()
})

test('backfill from the transcript, /tele commands, hide', async ($, on) => {
  engine(on, [
    { role: 'user', text: 'do it', toolUses: [] },
    { role: 'assistant', text: 'Looking around first.', toolUses: [{ tool_use_id: 'a', tool: 'Glob', input: {} }] },
    { role: 'assistant', text: 'All done.', toolUses: [] },
  ])
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })

  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })
  expect((await ui.find({ type: 'Text', text: /2\/2/ }))?.text).toBe(' 2/2')
  expect(await ui.find({ type: 'Text', text: /All done/ })).toBeDefined()

  const r1 = await $.command.run({ command: 'tele', args: 'first' } as any)
  expect((r1 as any).text).toContain('oldest')
  expect(await ui.find({ type: 'Text', text: /Looking around/ })).toBeDefined()

  await $.command.run({ command: 'tele', args: 'off' } as any)
  expect(await ui.find({ type: 'Text', text: /Looking around/ })).toBeUndefined()
  await $.command.run({ command: 'tele', args: '' } as any)
  expect(await ui.find({ type: 'Text', text: /Looking around/ })).toBeDefined()
  await ui.unmount()
})

test('the timeline pane lists every entry and jumps on press', async ($, on) => {
  const script = engine(on)
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  script.push({ answer: 'one', tools: ['Read'] }, { answer: 'two', tools: ['Edit'] })
  await runStep($, 0)
  await runStep($, 1)

  for (const surface of ['terminal', 'desktop'] as const) {
    const pane = await $.ui.mount({
      plugin: 'teleprompter',
      component: 'Pane',
      requestId: 'teleprompter-timeline',
      surface,
      props: {
        title: 'Teleprompter · timeline',
        isFocused: false,
        bodyColumns: 50,
        placement: 'dock',
        scroll: { offset: 0, bodyRows: 30 },
        view: {},
      },
    } as any)
    expect((await pane.find({ type: 'Text', text: /entries/ }))?.text).toBe('2 entries')
    await pane.press({ key: 'go-1' })
    expect((await pane.find({ type: 'Text', text: /▶/ }))?.text).toBe('▶ #1')
    await pane.press({ key: 'go-2' })
    expect((await pane.find({ type: 'Text', text: /▶/ }))?.text).toBe('▶ #2')
    await pane.unmount()
  }
})


test('under `ctp split` (CTP_STRIP=1) the band starts hidden', async ($, on) => {
  const script = engine(on, [], { CTP_STRIP: '1' })
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  script.push({ answer: 'hello there', tools: ['Read'] })
  await runStep($, 0)
  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })
  expect(await ui.find({ type: 'Text', text: /hello there/ })).toBeUndefined()
  await $.command.run({ command: 'tele', args: 'on' } as any)
  expect(await ui.find({ type: 'Text', text: /hello there/ })).toBeDefined()
  await ui.unmount()
})

let row = 0
function append($: any, content: unknown[], door = 'response', type = 'assistant') {
  const origin = door === 'response' ? { kind: 'model', model: 'test' } : { kind: 'user' }
  return $.session.append({ message: { type, role: type === 'assistant' ? 'assistant' : 'user', content }, door, origin, uuid: `r${++row}` })
}

test('narration shows the moment the chat appends it, tools attach, the answer is marked', async ($, on) => {
  const script = engine(on)
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })

  // The text block lands before the step is over and before its tools run.
  await append($, [{ type: 'text', text: 'Reading the config first.' }])
  expect(await ui.find({ type: 'Text', text: /Reading the config/ })).toBeDefined()
  expect((await ui.find({ type: 'Text', text: /1\/1/ }))?.text).toBe(' 1/1')
  await append($, [{ type: 'tool_use', id: 't1', name: 'Read', input: {} }])
  await append($, [{ type: 'tool_use', id: 't2', name: 'Grep', input: {} }])
  expect((await ui.find({ type: 'Text', text: /→/ }))?.text).toBe(' → Read · Grep')

  // A subagent's rows stay out by default; a user's prompt is no narration.
  await $.session.append({ message: { type: 'assistant', role: 'assistant', content: [{ type: 'text', text: 'sub says hi' }] }, door: 'response', origin: { kind: 'model', model: 'test' }, uuid: 'sub1', agentId: 'a1' })
  await append($, [{ type: 'text', text: 'please continue' }], 'prompt', 'user')
  expect((await ui.find({ type: 'Text', text: /1\/1/ }))?.text).toBe(' 1/1')

  // A step whose text came through the chat is not recorded twice; with no
  // tool calls its entry becomes the answer.
  await append($, [{ type: 'text', text: 'All done.' }])
  script.push({ answer: 'All done.', tools: [] })
  await runStep($, 1)
  expect((await ui.find({ type: 'Text', text: /2\/2/ }))?.text).toBe(' 2/2')
  expect(await ui.find({ type: 'Text', text: /answer/ })).toBeDefined()

  // The other order: the step ends first, its row follows. Still one entry.
  script.push({ answer: 'Checked twice.', tools: ['Bash'] })
  await runStep($, 2)
  await append($, [{ type: 'text', text: 'Checked twice.' }])
  await append($, [{ type: 'tool_use', id: 't3', name: 'Bash', input: {} }])
  expect((await ui.find({ type: 'Text', text: /3\/3/ }))?.text).toBe(' 3/3')
  expect((await ui.find({ type: 'Text', text: /→/ }))?.text).toBe(' → Bash')
  await ui.unmount()
})

test('only the current conversation: /clear empties, another session seeds its own past', async ($, on) => {
  const sess = { id: 'session-A', past: [] as unknown[] }
  engine(on, [], {}, sess)
  await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  const ui = await $.ui.mount({ ...BAND, surface: 'terminal' })
  await append($, [{ type: 'text', text: 'Work of session A.' }])
  expect(await ui.find({ type: 'Text', text: /session A/ })).toBeDefined()

  // /clear: no session.start follows, the strip empties at once.
  await $.session.end({ reason: 'clear', sessionId: 'session-A', resume: {} } as any)
  expect(await ui.find({ type: 'Text', text: /session A/ })).toBeUndefined()

  // A resume into B: B's own past appears with its first row, A's never.
  sess.id = 'session-B'
  sess.past = [{ role: 'assistant', text: 'Earlier work of session B.', toolUses: [{ tool_use_id: 'x', tool: 'Edit', input: {} }] }]
  await append($, [{ type: 'text', text: 'hello' }], 'prompt', 'user')
  expect(await ui.find({ type: 'Text', text: /Earlier work of session B/ })).toBeDefined()
  expect(await ui.find({ type: 'Text', text: /session A/ })).toBeUndefined()
  await append($, [{ type: 'text', text: 'New work in B.' }])
  expect((await ui.find({ type: 'Text', text: /2\/2/ }))?.text).toBe(' 2/2')
  await ui.unmount()
})

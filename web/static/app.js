const $ = (id) => document.getElementById(id)
const ICONS = {
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4M2 12h2m16 0h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  close: '<path d="M6 6l12 12M18 6 6 18"/>',
  edit: '<path d="M4 20h4L19 9l-4-4L4 16zM13 7l4 4"/>',
  trash: '<path d="M4 7h16M10 11v6m4-6v6M6 7l1 13h10l1-13M9 7V4h6v3"/>',
}
// Markup is only ever built from these constants; names always go through
// textContent.
function icon(name) {
  const t = document.createElement('template')
  t.innerHTML = `<svg class="i" viewBox="0 0 24 24" aria-hidden="true">${ICONS[name]}</svg>`
  return t.content.firstChild
}
function el(tag, props = {}, ...children) {
  const n = document.createElement(tag)
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v)
    else if (k === 'class') n.className = v
    else n.setAttribute(k, v === true ? '' : v)
  }
  n.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false))
  return n
}
const iconBtn = (name, label, onclick, cls = '') => el('button', { class: `icon-btn ${cls}`, type: 'button', 'aria-label': label, title: label, onclick }, icon(name))

const KINDS = { info: 'Information', maintenance: 'Maintenance', outage: 'Outage' }
let state = null
// The state, and when it was read: a form can stay open for long.
function take(next) { state = { ...next, at: Date.now() } }
const shown = ({ now, at, ...rest }) => JSON.stringify(rest)

async function api(path, method = 'GET', body) {
  let res
  try {
    res = await fetch(path, { method, headers: body && { 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) })
  } catch { throw new Error('The server did not answer. Is the VPN on?') }
  if (res.status === 401) { location.href = '/auth/login'; return new Promise(() => {}) }
  const out = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(out.error || `The server answered ${res.status}.`)
  return out
}
// Every change answers with the new state. A second click while one is on its
// way must not do it twice.
const pending = new Set()
let changes = 0
async function change(path, method, body, done) {
  const key = `${method} ${path}`
  if (pending.has(key)) return false
  pending.add(key)
  try {
    const next = await api(path, method, body)
    changes++
    take(next)
    draw()
    if (done) toast(done)
    return true
  } catch (e) {
    toast(e.message, true)
    return false
  } finally {
    pending.delete(key)
  }
}
// Kept here: redrawing a dialog takes it off the page while it is inside.
const toasts = $('toasts')
function toast(text, bad) {
  const t = el('div', { class: bad ? 'toast bad' : 'toast' }, text)
  // An open dialog covers the page: show the message inside it.
  const host = $('confirm').open ? $('confirm') : $('drawer').open ? $('drawer') : document.body
  host.append(toasts)
  toasts.append(t)
  setTimeout(() => t.remove(), bad ? 8000 : 4000)
}
function confirm(title, text, action, run, tone = 'danger') {
  const d = $('confirm')
  d.replaceChildren(
    el('h2', { id: 'confirm-title' }, title), el('p', {}, text),
    el('div', { class: 'modal-act' },
      el('button', { class: 'btn', type: 'button', autofocus: true, onclick: () => d.close() }, 'Cancel'),
      el('button', { class: `btn ${tone}`, type: 'button', onclick: () => { d.close(); run() } }, action)))
  d.showModal()
}

// Page
const LISTS = [['showing', 'On the homepage'], ['planned', 'Planned'], ['past', 'Over']]
function draw() {
  $('who').textContent = state.name
  $('demo').hidden = !state.demo
  const of = (s) => state.messages.filter((m) => m.state === s).reverse()
  const n = of('showing').length
  $('hero').dataset.state = of('showing').some((m) => m.kind === 'outage') ? 'bad' : n ? 'loading' : 'good'
  $('headline').textContent = n ? `${n} ${n === 1 ? 'message' : 'messages'} on the homepage` : 'Nothing on the homepage'
  $('subline').textContent = 'Everyone can read these messages, without signing in. Changes show within a minute.'
  $('discord').disabled = state.discord.managed
  $('discord').title = state.discord.managed ? 'Set in the configuration' : ''
  $('discord').textContent = state.discord.on ? 'Discord is connected' : 'Connect Discord'
  $('problem').hidden = !state.discord.problem
  $('problem').textContent = `Discord is behind, trying again: ${state.discord.problem}`
  $('presets').replaceChildren(...state.presets.map((p) => el('span', { class: `preset ${p.kind}` },
    el('button', { type: 'button', onclick: () => edit({ ...p, id: '', end: p.hours ? later(p.hours) : '' }) }, p.name),
    iconBtn('close', `Delete the preset ${p.name}`, () => confirm(`Delete the preset ${p.name}?`, 'Messages already written from it stay.', 'Delete',
      () => change(`/api/presets/${p.id}`, 'DELETE', undefined, 'Preset deleted')), 'delete'))))
  $('lists').replaceChildren(...LISTS.flatMap(([s, title]) => {
    const list = of(s).slice(0, 20)
    return list.length ? [el('h2', { class: 'section' }, title), el('div', { class: 'messages' }, list.map(row))] : []
  }))
}

function row(m) {
  return el('article', { class: `message ${m.kind} ${m.state}` },
    el('div', {}, el('h3', {}, m.title), m.body && el('p', {}, m.body),
      el('p', { class: 'sub' }, [KINDS[m.kind], m.state === 'past' ? '' : m.when || 'Until you end it', `by ${m.by}`, m.post ? 'on Discord' : m.discord && m.state !== 'past' ? (m.state === 'planned' ? 'Discord at the start' : 'going to Discord') : ''].filter(Boolean).join(' · '))),
    el('div', { class: 'act' },
      m.state === 'past' ? el('button', { class: 'btn quiet', type: 'button', onclick: () => edit({ ...m, id: '', start: '', end: '' }) }, 'Use again')
        : [el('button', { class: 'btn', type: 'button', onclick: () => change(`/api/messages/${m.id}/end`, 'POST', undefined, 'Taken off the homepage') }, m.state === 'showing' ? 'End now' : 'Cancel'),
          iconBtn('edit', `Edit ${m.title}`, () => edit(m))],
      iconBtn('trash', `Delete ${m.title}`, () => confirm('Delete this message?', m.title, 'Delete', () => change(`/api/messages/${m.id}`, 'DELETE', undefined, 'Deleted')), 'delete')))
}

// The app's local time, whatever the browser's time zone.
const utc = (local) => new Date(`${local}:00Z`)
const clock = () => new Date(+utc(state.now) + Date.now() - state.at).toISOString().slice(0, 16)
const later = (hours, from = clock()) => new Date(+utc(from) + hours * 3600e3).toISOString().slice(0, 16)
const nice = new Intl.DateTimeFormat('en-GB', { weekday: 'short', day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit', timeZone: 'UTC' })

function edit(m) {
  const v = { kind: 'info', title: '', body: '', link: '', start: '', end: '', ahead: true, ...m }
  const f = {
    kind: el('select', {}, Object.entries(KINDS).map(([k, t]) => el('option', { value: k, selected: k === v.kind }, t))),
    title: el('input', { required: true, maxlength: 120, value: v.title }),
    body: el('textarea', { maxlength: 600 }, v.body),
    link: el('input', { type: 'url', value: v.link, placeholder: 'https://', pattern: 'https://.*' }),
    start: el('input', { type: 'datetime-local', value: v.start }),
    end: el('input', { type: 'datetime-local', value: v.end }),
    ahead: el('input', { type: 'checkbox', checked: v.id ? v.ahead : true }),
    discord: el('input', { type: 'checkbox', checked: state.discord.on && (v.id ? v.discord : true), disabled: !state.discord.on }),
  }
  const preview = el('div')
  const ahead = el('label', { class: 'check' }, f.ahead, 'Show it right away, before the start')
  const show = () => {
    const future = f.start.value > clock()
    ahead.hidden = !future
    const when = future ? `From ${nice.format(utc(f.start.value))}${f.end.value ? ` to ${nice.format(utc(f.end.value))}` : ''}` : f.end.value ? `Until ${nice.format(utc(f.end.value))}` : ''
    preview.className = `banner ${f.kind.value}`
    preview.replaceChildren(...[el('strong', {}, f.title.value || 'Title'), f.body.value && el('p', {}, f.body.value), when && el('small', {}, when)].filter(Boolean))
  }
  const text = () => ({ kind: f.kind.value, title: f.title.value, body: f.body.value, link: f.link.value })
  const quick = [[1, '1 h'], [2, '2 h'], [4, '4 h'], [24, '1 day']].map(([h, t]) =>
    el('button', { class: 'btn', type: 'button', onclick: () => { f.end.value = later(h, f.start.value > clock() ? f.start.value : clock()); show() } }, t))
  const save = async (e) => {
    e.preventDefault()
    const body = { ...text(), start: f.start.value, end: f.end.value, ahead: f.ahead.checked, discord: f.discord.checked }
    if (await change(v.id ? `/api/messages/${v.id}` : '/api/messages', v.id ? 'PUT' : 'POST', body, v.id ? 'Saved' : 'Published')) $('drawer').close()
  }
  const form = el('form', { class: 'form', onsubmit: save, oninput: show },
    preview,
    field('Kind', f.kind), field('Title', f.title), field('Text', f.body), field('Link', f.link, 'Optional.'),
    el('fieldset', {}, el('legend', {}, 'When'),
      el('div', { class: 'line' }, field('Start', f.start, 'Empty: now.'), field('End', f.end, 'Empty: until you end it.')),
      el('div', { class: 'line' }, el('span', { class: 'fit' }, 'Lasts'), quick.map((b) => { b.classList.add('fit'); return b })),
      ahead, el('small', {}, `Times are for ${state.timezone}. It leaves the homepage by itself at the end.`)),
    el('label', { class: 'check' }, f.discord, state.discord.on ? 'Also on Discord' : 'Also on Discord (connect it first)'),
    el('div', { class: 'form-act' },
      el('button', { class: 'btn quiet left', type: 'button', onclick: () => form.reportValidity() && savePreset(text(), f) }, 'Save as preset'),
      el('button', { class: 'btn primary', type: 'submit' }, v.id ? 'Save' : 'Publish')))
  drawer(v.id ? 'Edit the message' : 'New message', form)
  show()
}

function savePreset(text, f) {
  const from = f.start.value || clock()
  const hours = f.end.value ? Math.max(1, Math.round((utc(f.end.value) - utc(from)) / 3600e3)) : 0
  const name = el('input', { required: true, maxlength: 40, value: text.title.slice(0, 40), 'aria-label': 'Name' })
  const d = $('confirm')
  d.replaceChildren(el('form', { onsubmit: async (e) => {
    e.preventDefault()
    if (await change('/api/presets', 'POST', { name: name.value, ...text, hours }, 'Preset saved')) d.close()
  } }, el('h2', { id: 'confirm-title' }, 'Save as preset'), el('p', {}, 'The same name replaces the old preset.'), el('label', {}, 'Name', name),
  el('div', { class: 'modal-act' }, el('button', { class: 'btn', type: 'button', onclick: () => d.close() }, 'Cancel'), el('button', { class: 'btn primary', type: 'submit' }, 'Save'))))
  d.showModal()
}

function showDiscord() {
  const hook = el('input', { type: 'password', required: true, autocomplete: 'off', placeholder: 'https://discord.com/api/webhooks/…' })
  const save = async (e) => {
    e.preventDefault()
    if (await change('/api/discord', 'PUT', { webhook: hook.value }, 'Connected: a test message is in the channel')) $('drawer').close()
  }
  drawer('Discord', el('form', { class: 'form', onsubmit: save },
    el('p', {}, 'Messages are posted in one channel, and edited there when you change or end them.'),
    field(state.discord.on ? 'Replace the webhook' : 'Webhook', hook, 'In Discord: Edit Channel, Integrations, Webhooks, New Webhook, Copy Webhook URL. It is a secret, and is never shown again here.'),
    el('div', { class: 'form-act' },
      state.discord.on && el('button', { class: 'btn quiet left', type: 'button', onclick: () => confirm('Disconnect Discord?', 'What was posted stays there, and is no longer updated.', 'Disconnect',
        async () => { if (await change('/api/discord', 'DELETE', undefined, 'Disconnected')) $('drawer').close() }) }, 'Disconnect'),
      el('button', { class: 'btn primary', type: 'submit' }, 'Connect'))))
}

// Dialogs
function drawer(title, ...content) {
  const d = $('drawer')
  d.replaceChildren(el('div', { class: 'd-head' }, el('div', {}, el('h2', { id: 'drawer-title' }, title)), iconBtn('close', 'Close', () => d.close())), ...content)
  if (!d.open) d.showModal()
  d.scrollTop = 0
}
const field = (label, input, hint) => el('label', { class: 'field' }, el('span', {}, label), input, hint && el('small', {}, hint))

// Start
$('theme').append(icon('sun'))
$('theme').addEventListener('click', () => {
  const root = document.documentElement
  const light = root.dataset.theme ? root.dataset.theme === 'light' : matchMedia('(prefers-color-scheme: light)').matches
  root.dataset.theme = light ? 'dark' : 'light'
  localStorage.setItem('theme', root.dataset.theme)
})
$('drawer').addEventListener('close', () => document.body.append(toasts))
$('confirm').addEventListener('close', () => ($('drawer').open ? $('drawer') : document.body).append(toasts))
$('add').addEventListener('click', () => edit())
$('discord').addEventListener('click', showDiscord)
async function refresh() {
  // A form being filled in must not change under the user.
  if (document.hidden || $('drawer').open || $('confirm').open) return
  const before = changes
  try {
    const next = await api('/api/state')
    // Something changed meanwhile: this answer may be older.
    if (before !== changes) return
    const same = state && shown(state) === shown(next)
    take(next)
    // Drawing again would lose the focus and be read out loud each minute.
    if (!same) draw()
  } catch (e) {
    if (state) return
    $('hero').dataset.state = 'bad'
    $('headline').textContent = 'The messages could not be read'
    $('subline').textContent = e.message
  }
}
document.addEventListener('visibilitychange', refresh)
setInterval(refresh, 60e3)
refresh()

// The page for new Proxmox servers. Everything happens here, in the browser.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { formatIP, parseIP } from './ip.js'
import { interfaces, notPublic, parseBlocks, routes, rows, shared, wan } from './subnet.js'

const $ = (id) => document.getElementById(id)
const el = (tag, text, name) => { const e = document.createElement(tag); if (text) e.textContent = text; if (name) e.className = name; return e }
const show = (id, on) => { $(id).hidden = !on }
const say = (id, text) => { $(id).textContent = text; show(id, !!text) }
const good = (x) => parseIP(x) !== null

const odd = {
  private: 'Some of these addresses are private. Nobody reaches them from the internet.', shared: 'Some of these addresses are of 100.64.0.0/10, which providers share between customers. Nobody reaches them from the internet.',
  example: 'Some of these addresses are only for examples in documents. No provider hands them out.', special: 'Some of these addresses have a special meaning. No provider hands them out.',
}
const roles = {
  router: ['Router', 'the router’s own address'], free: ['Yes', ''], network: ['No', 'the first address is the name of the network itself'],
  broadcast: ['No', 'the last address reaches all devices at once (broadcast)'], gateway: ['No', 'the gateway'], host: ['No', 'the Proxmox host itself'],
}

function draw() {
  const way = document.querySelector('input[name=way]:checked').value
  const found = parseBlocks($('yours').value), host = $('host').value.trim(), gateway = $('gateway').value.trim()
  const plan = { way, host, gateway, port: /^[\w.-]{1,15}$/.test($('port').value.trim()) ? $('port').value.trim() : '', blocks: found.blocks }
  const list = rows(plan), usable = list.filter((r) => r.role === 'free' || r.role === 'router').length
  say('wrong', found.wrong.length ? `Not an IPv4 address or a subnet of /20 to /32: ${found.wrong.join(', ')}` : '')
  say('moved', found.moved.length ? `Corrected to the start of the subnet: ${found.moved.join(', ')}` : '')
  show('six', found.six)
  say('odd', [...new Set(found.blocks.map((b) => notPublic(b.first)).filter(Boolean))].map((x) => odd[x]).join(' '))
  say('badhost', host && !good(host) ? 'Enter an IPv4 address.' : ''); say('badgateway', gateway && !good(gateway) ? 'Enter an IPv4 address.' : '')

  const both = good(host) && good(gateway), inside = way !== 'line' || [host, gateway].every((x) => list.some((r) => r.ip === x))
  show('notinside', both && way === 'line' && !inside)
  const ready = both && inside && (way !== 'line' || found.blocks.length > 0)
  show('fill', !ready); show('config', ready)
  if (ready) {
    const net = wan(plan), one = shared(plan)
    $('what').textContent = one ? 'The server has one address, and the host keeps it. It passes everything that arrives on to the router, except TCP 22 (SSH) and 8006 (the web interface of Proxmox).'
      : way === 'routed' ? 'The host keeps its own address and passes the others on to the router.' : way === 'bridge' ? 'The host is the gateway of a bridge for your virtual machines.' : 'The host and your virtual machines are on the provider’s cable, each with an address of the subnet.'
    show('noport', !plan.port)
    $('interfaces').textContent = interfaces(plan).trimEnd()
    show('sysctl', way !== 'line')
    $('apply').textContent = way === 'line' ? 'ifreload -a' : 'sysctl --system && ifreload -a'
    show('torouter', !!net); show('toguests', !net)
    if (net) { $('bridge').textContent = net.bridge; $('address').textContent = net.address; $('via').textContent = net.gateway }
    $('hostagain').textContent = host
    const now = routes(plan)
    show('later', way !== 'line'); show('now', now.length > 0)
    $('routes').textContent = now.map((r) => `ip route replace ${r}`).join('\n')
  }

  show('all', list.length > 0)
  $('count').textContent = usable === list.length ? (list.length === 1 ? 'It can be used.' : `All ${list.length} can be used.`) : `${usable} of ${list.length} can be used.`
  $('rows').replaceChildren(...list.map((r) => {
    const tr = el('tr'), use = el('td'), [yes, why] = roles[r.role]
    use.append(el('span', yes, yes === 'No' ? 'tag no' : 'tag'), ' ' + why)
    tr.append(el('td', r.ip, 'mono'), use)
    return tr
  }))
}

document.addEventListener('input', draw)
document.addEventListener('click', async (e) => {
  const b = e.target.closest('button')
  if (b?.dataset.copy) {
    const from = $(b.dataset.copy), was = b.textContent
    try { await navigator.clipboard.writeText(from.textContent + '\n'); b.textContent = 'Copied' } catch { getSelection().selectAllChildren(from); b.textContent = 'Selected: copy it' }
    setTimeout(() => { b.textContent = was }, 1800)
  } else if (b?.id === 'example') {
    $('yours').value = '203.0.113.40/29\n' + formatIP(parseIP('192.0.2.7')); $('host').value = '198.51.100.10'; $('gateway').value = '198.51.100.1'; $('port').value = 'eno1'
    draw()
  }
})
draw()
$('example').disabled = false

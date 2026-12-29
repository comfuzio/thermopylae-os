// The page for new Proxmox servers. Everything happens here, in the browser.
// SPDX-License-Identifier: AGPL-3.0-or-later
import { formatIP, parseIP } from './ip.js?31cb5910'
import { alongside, bridgeFor, changes, commands, inner, lanFor, parseKeep, plainFile, readFile, routed, subnet6, taken, trouble6 } from './proxmox.js?31cb5910'
import { checks, routers } from './routers.js?31cb5910'
import { extra, interfaces, missing, notPublic, parseBlocks, rows, six, wan, wan6 } from './subnet.js?31cb5910'

const $ = (id) => document.getElementById(id)
const el = (tag, text, name) => { const e = document.createElement(tag); if (text) e.textContent = text; if (name) e.className = name; return e }
const button = (from) => { const b = el('button', 'Copy'); b.type = 'button'; b.dataset.copy = from; return b }
// A step is a text, or commands.
let codes = 0
const step = (x) => {
  if (!x.code) return el('p', x)
  const box = el('div', '', 'code'), pre = el('pre', x.code), id = `code${codes++}`
  pre.id = id; pre.tabIndex = 0; box.append(pre, button(id))
  return box
}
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

const lacks = {
  file: 'Paste the network file of the host to get it back with what the router needs.', address: 'The host has its address from DHCP. This way needs a fixed one.',
  blocks: 'Enter the addresses that you got.', inside: 'In this case, the address of the host and the gateway are both in the subnet.',
}
let text = '', seen = ''

// A file from here: what it has already is where it goes on.
function pasted() {
  const was = readFile($('file').value)?.before, id = JSON.stringify(was ?? '')
  if (!was || id === seen) return
  seen = id
  const now = parseBlocks($('yours').value).blocks.map((x) => x.text), more = was.extras.filter((x) => !now.includes(x))
  if (was.six && !parseBlocks($('yours').value).six) more.push(was.six)
  if (more.length) $('yours').value = [...more, $('yours').value.trim()].filter(Boolean).join('\n')
  if (was.way === 'routed') { $('share').checked = was.share; if (was.keep) $('keep').value = was.keep }
  document.querySelector(`input[name=way][value=${was.way}]`).checked = true
}

function draw() {
  const way = document.querySelector('input[name=way]:checked').value, old = $('file').value.trim()
  const found = parseBlocks($('yours').value), host = $('host').value.trim(), gateway = $('gateway').value.trim(), port = $('port').value.trim()
  const main = readFile(old ? $('file').value : good(host) && good(gateway) ? plainFile(/^[\w.-]{1,15}$/.test(port) ? port : 'eno1', host, gateway) : '')
  const others = $('others').value, file = main?.included ? alongside(main, others) : main
  show('otherbox', !!old && !!main?.included); say('badothers', others.trim() && !readFile(others) ? 'This is not a network file. It has lines that begin with “auto” and “iface”.' : '')
  const ports = parseKeep($('keep').value), share = $('share').checked, up = file?.uplink
  const plan = { way, blocks: found.blocks, file, share, keep: ports.keep, six: found.six, lan: $('lan').checked }
  const list = rows(plan), usable = list.filter((r) => r.role === 'free' || r.role === 'router').length
  say('badfile', old && !file ? 'This is not a network file. It has lines that begin with “auto” and “iface”.' : '')
  say('found', old && up ? `The host goes out through ${up.name}, ${up.address ? `with ${up.address} and the gateway ${up.gateway}` : 'with an address from DHCP'}.${file.before ? ` It has the bridge ${file.before.name} for the router already. You can add addresses, or take some away.` : ''}` : '')
  show('nouplink', !!old && !!file && !up); show('nofile', !old)
  say('strange', old && file?.strange.length ? `The start seems to be missing. Before the first “auto” or “iface” there is: ${file.strange[0]}` : '')
  show('forwards', !!old && way === 'routed' && !!file?.forwards.length); $('forwardlist').replaceChildren(...(file?.forwards ?? []).map((x) => el('li', x)))
  const bad = old && file?.badDev.length ? file.badDev : []
  $('baddev').replaceChildren(...bad.map((b) => el('p', b.kind === 'rule'
    ? `This firewall line uses ${b.dev}, which is no interface in the file. It matches nothing until ${b.dev} appears: ${b.line}`
    : file.included
      ? `This line sends to ${b.dev}, which is not in what you pasted. If one of its other files has it, paste that one below. If not, this line fails each time the network starts: ${b.line}`
      : `This line sends to ${b.dev}, which is no interface in the file, so it fails each time the network starts: ${b.line}`, 'note small')))
  const covered = (x) => { const l = parseBlocks(x).blocks[0]; return !l || found.blocks.some((y) => y.first <= l.first && l.last <= y.last) }
  const lost = (file?.before?.extras ?? []).filter((x) => !covered(x)), clash = file ? taken(file, extra(plan), found.six) : []
  const route = file ? routed(file, extra(plan)) : { lose: [], miss: [] }, onBridge = (l) => l.map((x) => x.bridge ? `${x.ip} on ${x.bridge}` : x.ip).join(', ')
  say('lost', lost.length ? `The host passes these on now, but they are not in your list: ${lost.join(', ')}. The new file takes them away. Do that only when your provider no longer sends them to this server: some block a server that sends such packets back.` : '')
  say('taken', clash.length ? `The host has these itself: ${clash.join(', ')}. Take them out of the file, or they do not reach the router.` : '')
  say('inuse', route.lose.length ? `The host already sends these to a machine: ${onBridge(route.lose)}. With the new file, that machine loses them. Give it another address, or connect it to the new bridge.` : '')
  say('miss', route.miss.length ? `These stay with the machine that has them now: ${onBridge(route.miss)}. The host has a route of its own for them, so the new setup does not get them. Take that route out when the machine no longer needs them.` : '')
  show('sharing', way === 'routed'); show('keeping', share); say('badkeep', ports.wrong.length ? `Not a port: ${ports.wrong.join(', ')}` : ''); show('nokeep', !ports.keep.tcp.length)
  say('wrong', found.wrong.length ? `Not an IPv4 address or a subnet of /20 to /32: ${found.wrong.join(', ')}` : '')
  say('moved', found.moved.length ? `Corrected to the start of the subnet: ${found.moved.join(', ')}` : '')
  say('badsix', found.badSix.length ? `Not one IPv6 subnet of /32 to /64: ${found.badSix.join(', ')}` : '')
  const bad6 = file && found.six ? (way === 'line' ? 'cable' : trouble6(file, found.six)) : '', offer = file && !found.six && way !== 'line' ? subnet6(file) : ''
  say('six', { auto: 'The IPv6 subnet is left out: the host gets its IPv6 address by itself (auto or DHCP). This needs a fixed one.', cable: 'The IPv6 subnet is left out: the provider’s gateway is on the cable with its addresses, and does not send them to the host.' }[bad6] ?? '')
  show('offer', !!offer); $('offered').textContent = offer
  say('odd', [...new Set(found.blocks.map((b) => notPublic(b.first)).filter(Boolean))].map((x) => odd[x]).join(' '))
  say('badhost', host && !good(host) ? 'Enter an IPv4 address.' : ''); say('badgateway', gateway && !good(gateway) ? 'Enter an IPv4 address.' : '')

  const lack = missing(plan), ready = !lack && !(way === 'routed' && share && ports.wrong.length)
  say('fill', lack ? lacks[lack] : ''); show('config', ready)
  if (ready) {
    const net = wan(plan)
    text = interfaces(plan)
    const marked = changes(old ? file.pasted : '', text), same = marked.every((l) => !l.mark)
    show('same', same); show('steps', !same)
    $('save').textContent = commands.save; $('apply').textContent = commands.apply; $('confirm').textContent = commands.keep
    $('interfaces').replaceChildren(...marked.map((l) => el('span', l.text || ' ', `line ${{ '+': 'new', '-': 'gone' }[l.mark] ?? ''}`)))
    show('torouter', !!net); show('toguests', !net); show('why', way === 'routed')
    for (const x of ['later2', 'later3', 'later4']) show(x, way === 'routed')
    const lan = way === 'routed' ? inner(file) || ($('lan').checked ? lanFor(file) : '') : ''
    show('lanbox', way === 'routed' && !inner(file)); show('path', way === 'routed')
    if (way === 'routed') { $('phost').textContent = up.address || 'address from DHCP'; $('pbridge').textContent = net.bridge; $('pvia').textContent = net.gateway; $('prouter').textContent = net.address.split('/')[0]; $('plan').textContent = lan || 'the bridge for your networks' }
    show('second', !!lan); $('lanname').textContent = lan
    if (net) { $('bridge').textContent = net.bridge; $('address').textContent = net.address; $('via').textContent = net.gateway }
    const net6 = wan6(plan), guests6 = !net && six(plan)
    show('torouter6', !!net6); if (net6) { $('prefix6').textContent = net6.prefix; $('via6').textContent = net6.gateway; $('address6').textContent = net6.address; $('hostprivate').textContent = net.gateway }
    codes = 0
    if (net) {
      const bits = Number(net.address.split('/')[1]), six6 = net6 && { ...net6, net: net6.prefix.replace(/\/\d+$/, '/64'), lan: net6.prefix.replace(/\/\d+$/, '1/64') }
      const values = { ...net, bits, mask: formatIP(2 ** 32 - 2 ** (32 - bits)), six: six6, extras: way === 'routed' ? extra(plan) : [], uplink: up.name }, r = routers[$('router').value]
      $('routersteps').replaceChildren(...r.steps(values).map((x) => { const li = el('li'); li.append(step(x)); return li }))
      show('untested', !r.tested)
      $('checks').replaceChildren(...(way === 'routed' ? checks(values) : []).map(([q, list]) => { const d = el('details'); d.append(el('summary', q), ...list.map(step)); return d }))
    }
    show('trouble', way === 'routed')
    show('toguests6', !!guests6); $('guests6').textContent = guests6 || ''
    $('guestbridge').textContent = bridgeFor(file); $('hostagain').textContent = up.address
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

document.addEventListener('input', (e) => { if (e.target.id === 'file') pasted(); draw() })
document.addEventListener('click', async (e) => {
  const b = e.target.closest('button')
  if (b?.dataset.copy) {
    const from = $(b.dataset.copy), was = b.textContent
    try { await navigator.clipboard.writeText(b.dataset.copy === 'interfaces' ? text : from.textContent + '\n'); b.textContent = 'Copied' } catch { getSelection().selectAllChildren(from); b.textContent = 'Selected: copy it' }
    setTimeout(() => { b.textContent = was }, 1800)
  } else if (b?.id === 'addsix') {
    $('yours').value = [$('yours').value.trim(), $('offered').textContent].filter(Boolean).join('\n')
    draw()
  } else if (b?.id === 'example') {
    $('file').value = 'auto lo\niface lo inet loopback\n\niface eno1 inet manual\n\nauto vmbr0\niface vmbr0 inet static\n\taddress 198.51.100.10/26\n\tgateway 198.51.100.1\n\tbridge-ports eno1\n\tbridge-stp off\n\tbridge-fd 0\n\niface vmbr0 inet6 static\n\taddress 2001:db8:1:2::2/64\n\tgateway fe80::1\n'
    $('yours').value = '203.0.113.40/29\n192.0.2.7\n2001:db8:1:2::/64'
    draw()
  }
})
$('router').append(...Object.entries(routers).map(([id, r]) => { const o = el('option', r.name); o.value = id; return o }))
draw()
$('example').disabled = false

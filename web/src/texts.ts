// Every text of the interface, so that it can be translated in one place.
// Messages that come from the router itself are not here.
// SPDX-License-Identifier: AGPL-3.0-or-later
const s = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

export const t = {
  product: 'thermopylae-os',
  on: 'on', off: 'off', automatic: 'automatic',
  hours: (n: number) => s(Math.round(n * 10) / 10, 'hour', 'hours'),
  loading: 'Loading…',
  nav: {
    main: 'Main menu', skip: 'Skip to the content',
    dashboard: 'Dashboard', ports: 'Ports', devices: 'Devices', settings: 'Settings', history: 'History',
    internet: 'Internet', networks: 'Networks', vpn: 'VPN', routing: 'Routing', forwards: 'Port forwards', firewall: 'Firewall', lists: 'Address lists', packages: 'Packages', updates: 'Updates', cloud: 'Cloud', system: 'System',
    logout: 'Log out', theme: 'Colours', themes: { auto: 'As on this device', light: 'Light', dark: 'Dark' },
  },
  act: { done: 'Done', cancel: 'Cancel', remove: 'Delete', close: 'Close', up: 'Move up', down: 'Move down', advanced: 'Advanced' },
  roles: { wan: 'Internet', lan: 'LAN', trunk: 'Trunk', disabled: 'Disabled', none: 'Not set up' },

  login: {
    title: 'Log in', user: 'User name', password: 'Password', go: 'Log in', busy: 'Checking…',
    hint: 'Use the administrator account that you created during the setup on the console.',
    confirm: 'Log in to keep the change you just made.',
  },
  banner: {
    recovery: 'The latest configuration does not work, so the router runs an older one. Correct the settings below and apply them again.',
    rescue: 'No configuration works. Only your own networks are running, without internet. Correct the settings and apply them.',
    factory: 'This router is not set up yet. Connect a screen and keyboard, or use the serial console, and follow the setup.',
    offline: 'No connection to the router. Trying again…',
    other: (n: number) => `Another change is waiting for confirmation. Without one, the router undoes it in ${n} s.`,
    soon: (d: string) => `This early version is supported until ${d}. Please update.`, ended: (d: string) => `Support for this early version ended on ${d}. Everything keeps working, but security problems are no longer fixed in it. Please update.`, update: 'Go to the updates',
    stale: 'Someone else changed the configuration. Your own changes no longer fit.',
    reload: 'Load the new one and discard mine',
  },

  dashboard: {
    title: 'Dashboard', online: 'Online', offline: 'No internet', part: 'Online, but a connection is down',
    down: 'Down', up: 'Up', noAddress: 'No address yet',
    // Reasons the router gives for a missing connection.
    problems: {
      'the provider refused the user name or password': 'Your provider refused the user name or password.',
      'the provider stopped answering': 'Your provider stopped answering. The router keeps trying.',
      'the provider does not answer': 'Your provider does not answer. Check the cable and the VLAN number.',
    } as Record<string, string>,
    download: 'Download', upload: 'Upload', chart: (name: string) => `Throughput of ${name} during the last 5 minutes`,
    ports: 'Ports', events: 'Recent events', noEvents: 'Nothing has happened yet.',
    devices: 'Devices', allDevices: 'Show all', vpn: 'VPN', connections: 'Internet connections',
    table: 'Show as a table', tableShort: 'Table', time: 'Time', seconds: (n: number) => `${n} s ago`, now: 'now',
  },

  ports: {
    title: 'Ports', intro: 'Choose a port to change what it does.', front: 'Router ports',
    up: 'Connected', down: 'No cable, or the other side is off', new: 'New network card', missing: 'This network card is missing',
    role: 'What is it for?',
    roleHint: {
      wan: 'Connects to your modem or provider.',
      lan: 'Connects devices to one network. This is right for most ports.',
      trunk: 'Carries several networks at once, to a switch or access point that understands VLANs.',
      disabled: 'Nothing can use this port.',
    },
    name: 'Name', network: 'Network', untagged: 'Network without a tag', noUntagged: 'None', tagged: 'Tagged networks', mtu: 'MTU', mtuHint: 'Leave this empty unless you use jumbo frames.',
    mac: 'Network card', inUse: (u: string) => `This internet connection is in use by ${u}. Change those first.`,
    needsTagged: 'Choose at least one tagged network.', needsNetwork: 'Choose a network.', link: 'Link', now: 'Now', you: 'You are connected here',
  },

  networks: {
    title: 'Networks', intro: 'Each network is separate. Devices in different networks cannot reach each other unless a firewall rule allows it.',
    add: 'New network', name: 'Name', nameHint: 'Lower case letters, digits and _', address: 'Router address', addressHint: 'For example 10.0.20.1/24. The part behind the / is the size of the network.',
    dhcp: 'Give addresses to devices (DHCP)', start: 'First address', end: 'Last address', management: 'May manage this router', managementHint: 'Devices in this network can open this page and log in over SSH.',
    vlan: 'VLAN', lease: 'Addresses are valid for (hours)', via: 'Goes out through', ports: 'Ports', noPorts: 'No port carries this network yet. Choose it under Ports.', devices: 'Devices',
    ipv6: 'IPv6', ipv6Hint: 'Devices get IPv6 addresses from every internet connection that has IPv6.', subnet: 'IPv6 subnet number', subnetHint: 'Which part of each provider\'s IPv6 prefix this network uses. Every network needs its own number. With a prefix of /64, only 0 works.',
    subnetTaken: (n: string) => `The network ${n} already uses this number.`, waiting: 'Waiting for the provider',
    // Reasons the router gives for a network without IPv6.
    noIPv6: {
      'no internet connection has IPv6': 'No internet connection has IPv6. Turn it on under Internet.',
      'waiting for a prefix from the provider': 'Waiting for the provider to send an IPv6 prefix.',
      'the provider gave an address but no prefix': 'The provider gave this router an IPv6 address, but no prefix for your networks. If this router is behind another router, turn on prefix delegation (DHCPv6-PD) there.',
    } as Record<string, string>,
    noIPv6Vpn: (v: string) => `Off, because this network uses the VPN ${v}, which has no IPv6. Otherwise IPv6 would leave outside the VPN.`,
    noIPv6Device: (v: string) => `Off, because some of its devices use the VPN ${v} by their IPv4 address. Their IPv6 would leave outside the VPN.`,
    noIPv6Fit: 'The prefix from the provider is too small for this subnet number. Try 0.',
  },

  internet: {
    title: 'Internet', intro: 'One provider can send internet, telephone and TV over one port, each in a VLAN of its own. For another provider, give a port the role Internet.',
    add: 'Add a VLAN', services: 'Telephone and TV from your provider', goes: 'Goes to', passed: 'Passed through', nowhere: 'No port yet',
    kind: 'What is in it?', kinds: {
      box: ['Telephone or TV, for the provider\'s box', 'The box gets a port of its own and works as if it were plugged into the fibre. It cannot reach your networks.'],
      voice: ['Telephone, for your own phone', 'Your phone stays in your network, and the router passes its calls to the provider.'],
      internet: ['Internet', 'Another connection, shared or as a backup.'],
    } as Record<'box' | 'voice' | 'internet', [string, string]>,
    on: 'Internet port', vlanAsk: 'The number your provider uses for it. If you don\'t know it, look at your provider\'s router or ask there.', name: 'Name', nameHint: 'For example tv or voice.', needsVlan: 'Another connection already uses this port without a VLAN.',
    out: 'Comes out at port', outHint: 'Plug the box in there. For a switch, choose it as a tagged network under Ports instead.', outNone: 'Choose later, under Ports', instead: (n: string) => `now ${n}`,
    as: 'VLAN on your side', asHint: 'Only needed if one of your networks has the same number.', asTaken: 'One of your networks already has this number. Enter another one for your side.',
    only: 'Addresses of the telephone service', onlyHint: 'Your provider\'s telephone servers, for example 10.99.0.0/16. Only traffic to them goes this way.', onlyNeeded: 'Enter addresses such as 10.99.0.0/16.', checkNone: 'Leave this empty, unless you know an address there that answers.',
    addressing: 'Address', dhcp: 'From the provider (DHCP)', pppoe: 'With a user name and password (PPPoE)', static: 'Fixed', address: 'Address with size', addressHint: 'For example 198.51.100.2/24', gateway: 'Gateway',
    speed: 'Smart queues', speedHint: 'Keeps calls and games smooth while something large is loading. Enter what your provider really delivers.', down: 'Download (Mbit/s)', up: 'Upload (Mbit/s)', both: 'Enter both speeds, or none.',
    tier: 'Priority', tierHint: 'The router uses the working connections with the lowest number. Give a backup a higher number.', weight: 'Share', weightHint: 'How much traffic it gets, compared with others of the same priority.',
    check: 'Test addresses', checkHint: 'The router pings these to see whether the connection works. Leave this empty for the default.',
    status: 'Status', role: 'Use', port: 'Port',
    username: 'User name', password: 'Password', keep: 'Unchanged', login: 'Your provider gave you these.', needed: 'Your provider gave you this. Please enter it.',
    vlan: 'VLAN', vlanHint: 'Only if your provider names a VLAN number for the internet.', noVlan: 'None',
    ipv6: 'IPv6', ipv6Hint: 'Asks the provider for an IPv6 address, and for a prefix with addresses for your networks.', prefix: 'IPv6 prefix', noIPv6: 'No IPv6 from the provider yet', noPrefix: 'IPv6 address, but no prefix for your networks',
  },

  vpn: {
    title: 'VPN', intro: 'Send a network through a WireGuard provider.', add: 'Add a VPN', empty: 'No VPN yet. Get a WireGuard file from your provider and add it here.',
    choose: 'Choose a file', drop: 'or drop it here, or paste its text below', text: 'Text of the file', name: 'Name', nameHint: 'For example the country. At most 12 lower case letters, digits, - and _', read: 'Read the file',
    notes: 'Left out', networks: 'Networks that use this VPN', networksHint: 'All their traffic and DNS questions go through the VPN.',
    kill: 'If the VPN is down, these networks are offline. This is intended: nothing leaves the router outside the VPN.',
    offline: (n: string) => `The VPN is down, so ${n} is offline. This is intended: nothing leaves outside the VPN.`,
    via: 'Connects through', viaAuto: 'The best connection', server: 'Server', mtu: 'MTU', dns: 'DNS server', address: 'Address in the VPN', address6: 'IPv6 address in the VPN', no6: 'This VPN carries no IPv6, so networks that use it get none.', none: 'None', status: 'Status', up: 'Up', down: 'Down', fresh: 'Not applied yet',
    leaving: (n: string) => `${n} will go directly to the internet, without a VPN.`,
    replaces: (n: string, v: string) => `${n} now goes through ${v}. That changes.`,
    tooLarge: 'This is not a WireGuard file.',
  },

  groups: {
    title: 'Groups', intro: 'A group combines internet connections and VPNs. Rules can send traffic to it.', add: 'New group', empty: 'No groups yet.', name: 'Name', members: 'Members',
    tier: 'Priority', weight: 'Share', share: (a: number, b: number) => `priority ${a}, share ${b}`,
    down: 'If all members are down', block: 'Stop the traffic (kill-switch)', fallback: 'Use any working connection', kill: 'Kill-switch', needs: 'Choose at least one member.',
  },
  rules: {
    title: 'Routing rules', one: 'Routing', intro: 'The first rule that matches decides which way traffic takes. Everything else uses the best connection.', add: 'New rule', empty: 'No rules. Everything uses the best connection.',
    network: 'Traffic from', any: 'All networks', source: 'Only these addresses', sourceHint: 'For example 10.0.20.0/28 or 10.0.20.5/32', dest: 'Only to', destHint: 'For example 192.0.2.0/24', protocol: 'Protocol', all: 'All', ports: 'Ports', portsHint: 'For example 443, 8000-8100', via: 'Goes through',
    automatic: 'the best connection', everything: 'everything', anyone: 'all networks', everyone: 'everyone', anywhere: 'anywhere', internet: 'the internet', to: (d: string) => `to ${d}`,
    exits: { wans: 'Internet connections', vpns: 'VPNs', groups: 'Groups' }, dnsHint: 'A rule for a whole network also takes its DNS questions along. A narrower rule does not.', match: 'Matches', order: 'Order',
  },
  firewall: {
    title: 'Firewall', one: 'Firewall', intro: 'Networks can reach the internet, but not each other. Rules change that. The first rule that matches decides.', add: 'New rule', empty: 'No rules. Networks reach the internet, but not each other.',
    from: 'From', to: 'To', action: 'Action', accept: 'Allow', drop: 'Block',
    lists: 'Only to addresses in these lists', listsHint: 'For example, block a list of known bad addresses, or allow a network only a few services. Lists hold IPv4 addresses, so such a rule does not apply to IPv6.',
  },
  forwards: {
    title: 'Port forwards', one: 'Port forward', intro: 'Makes a device in your network reachable from the internet. Your own devices reach it by the same address. If only some lists may connect, that is also true inside: only networks that may manage the router, and the addresses in those lists.', add: 'New port forward', empty: 'No port forwards. Nothing in your networks is reachable from the internet.',
    wan: 'Internet connection', protocol: 'Protocol', port: 'Port from outside', to: 'Send to device', toPort: 'Port of the device', from: 'Who may connect', everyone: 'Everyone', lists: 'Only these address lists',
    everyoneHint: 'Anyone on the internet can try to connect.', noLists: 'There are no address lists yet.', makeList: 'Create one', choose: 'Choose at least one list, or allow everyone.', outside: 'This address is not in one of your networks.', twice: 'This port is already forwarded.',
  },
  lists: {
    title: 'Address lists', intro: 'Use a list to decide who may connect to a port forward, or what a firewall rule applies to. For example, only accept visitors who come through Cloudflare, or block known bad addresses.', add: 'New list', empty: 'No lists yet.',
    name: 'Name', presets: 'Premade lists', presetsHint: 'The router updates these by itself.', ranges: (n: number) => (n ? s(n, 'range', 'ranges') : 'not loaded yet'), entries: 'Your own addresses', entriesHint: 'One per line, for example 192.0.2.7 or 203.0.113.0/24',
    needs: 'Choose a premade list or enter an address.', bad: (x: string) => `${x} is not an IPv4 address or range.`, contains: 'Contains', used: 'Used by', unused: 'Not used', own: (n: number) => s(n, 'own address', 'own addresses'),
  },
  system: {
    title: 'System', hostname: 'Name of the router', hostnameHint: 'Lower case letters, digits and -',
    resolver: 'DNS', resolverHint: 'How the router looks up names on the internet. Networks that use a VPN ask through the VPN instead.',
    eu: 'DNS4EU, encrypted', euHint: 'A European service, without filtering.', quad9: 'Quad9, encrypted', quad9Hint: 'A Swiss foundation. Blocks known malicious sites.', direct: 'The router itself', directHint: 'Asks the servers responsible for each name, unencrypted. Some providers interfere with this.', custom: 'Other encrypted servers', customHint: 'One per line, as address@name, for example 9.9.9.9@dns.quad9.net',
    badServer: (x: string) => `${x} must look like 9.9.9.9@dns.quad9.net`, badHost: 'Use lower case letters, digits and -.',
    generation: 'Running configuration',
  },

  packages: {
    title: 'Packages', intro: 'Optional programs. Each one runs apart from the rest of the router, and only if it carries our signature.',
    install: 'Install', update: (v: string) => `Update to ${v}`, remove: 'Remove', back: (v: string) => `Go back to ${v}`, check: 'Look for updates', checking: 'Looking…',
    checked: (d: string) => `The list of packages is from ${d}.`, never: 'The router has not asked for the list of packages yet.',
    installed: (v: string) => `Installed, ${v}`, not: 'Not installed', planned: 'Not applied yet', newer: 'Update available',
    loading: (a: number, b: number) => `Downloading… ${Math.floor(a / 1048576)} of ${Math.ceil(b / 1048576)} MB`, preparing: 'Downloading and checking…',
    ready: 'It is on the router and its signature is good. It starts when you apply the change below.',
    size: 'Download', memory: 'Memory', memoryNow: (n: number, free: number) => `about ${n} MB, ${free} MB are free`, talks: 'Talks to', license: 'Licence', mb: (n: number) => `${Math.ceil(n / 1048576)} MB`,
    tight: 'This router has little memory left. If it runs out, this program stops first, and routing goes on.',
    unsafe: (v: string) => `Version ${v} has a known security problem. Please update.`, problem: (p: string) => `It does not run: ${p}.`, old: (v: string) => `Version ${v} is older than the latest one.`,
    data: 'The data of this package is still on the router, for example its keys. It is used again if you install it again.', wipe: 'Delete its data', wipeAsk: (n: string) => `Delete everything ${n} has stored on this router? This cannot be undone.`,
    unsupported: 'This edition of thermopylae-os cannot install packages.',
  },
  updates: {
    title: 'Updates', intro: 'New versions of the router itself. Nothing is installed, and the router never restarts, unless you say so, here or in the cloud if you linked it.', system: 'The system', progress: 'Installation',
    available: (v: string) => `Version ${v} is available.`, newest: 'This is the newest version.', ready: (v: string) => `Version ${v} is installed. It starts at the next restart.`,
    install: (v: string) => `Install ${v}`, installing: (n: number) => `Installing… ${n} %. The router keeps working.`, news: (v: string) => `What is new in ${v}`,
    restart: 'Restart the router', restartInto: 'Restart now', restartAsk: (v: string) => `Restart now and start version ${v}? There is no internet for about a minute. If the new version does not start, the router goes back to this one by itself.`,
    restartOnlyAsk: 'Restart the router? There is no internet for about a minute.', restarting: 'The router restarts. This takes about a minute. Then log in here again.',
    failed: (v: string, now: string) => `Version ${v} did not start, so version ${now} runs again. Your settings are unchanged.`,
    supported: (d: string) => `Supported until ${d}.`,
    noNews: 'The router could not ask for updates:', checked: (d: string) => `Last looked on ${d}.`, never: 'The router has not looked for updates yet.',
    daily: 'Look for updates every day', dailyHint: 'The router asks our server in the EU which version is the newest. The server keeps no record of who asks.',
    unsupported: 'This edition of thermopylae-os is updated with Docker, not here.', show: 'Show what is new', toRestart: 'Go to the restart',
  },
  cloud: {
    title: 'Cloud', intro: 'See this router from anywhere, and update it from there. This is optional: without it, the router does the same and gets the same updates.',
    link: 'Link this router', linking: 'Linking…', linkHint: 'In the cloud, "Add a router" shows a code. Enter it here.', code: 'Code', codeHint: 'It works once, for 15 minutes.',
    updates: 'The cloud may start updates', updatesHint: 'At most once a day, and only to a newer version with our signature. The router then restarts, at the time you choose in the cloud.',
    gets: 'What the cloud gets', never: 'This, and how far an update is. Also the internet address the router connects from. It never gets settings, passwords, your devices, or what they do.',
    account: (a: string) => `Linked to ${a}`, since: (d: string) => `Since ${d}.`, contact: (d: string) => `The cloud last answered on ${d}.`, noContact: 'The cloud has not answered yet.',
    unlink: 'Unlink', unlinkAsk: 'Unlink this router? It keeps working as before, and still gets updates.', untold: 'The router is unlinked, but the cloud could not be told. Please remove the router there, too.',
    sent: 'The last message to the cloud', sentHint: 'Exactly as it was sent.', unsupported: 'This edition of thermopylae-os has no cloud link.',
  },
  tailscale: {
    title: 'Tailscale', status: 'Status', states: { starting: 'Starting…', login: 'Not logged in', approval: 'Waiting for approval', up: 'Connected', down: 'Not connected' },
    approval: 'An administrator of your tailnet still has to approve this router.', tailnet: 'Tailnet', name: 'Name', address: 'Addresses', devices: 'Other devices online',
    login: 'Log in', loginHint: 'Opens a page of Tailscale, or of your own server, where you allow this router.', open: 'Open the login page', waiting: 'Preparing the link…', key: 'Or use an auth key', keyHint: 'It is used once and not stored.', useKey: 'Use the key',
    logout: 'Leave the tailnet', logoutAsk: 'Leave the tailnet? If you are connected through it, you lose the connection.',
    manage: 'Manage this router from the tailnet', manageHint: 'Opens this page and SSH to the devices in your tailnet. Nothing else is open to them.',
    networks: 'Networks that the tailnet may reach', networksHint: 'You also have to approve these routes in the admin page of Tailscale. Devices in these networks cannot open connections to the tailnet.',
    server: 'Your own server', serverHint: 'For example https://headscale.example.eu. Leave this empty to use Tailscale\'s.', badServer: 'This must look like https://headscale.example.eu', hostname: 'Name in the tailnet', hostnameHint: 'Leave this empty to use the name of the router.',
    first: 'Apply the change first. Then you can log in here.',
  },

  crowdsec: {
    title: 'CrowdSec', on: 'On guard', starting: 'Starting…', first: 'It starts when you apply the change.',
    noticed: 'Noticed by this router, blocked now', shared: 'Blocked by the shared list', refused: 'Refused packets', nobody: 'Nobody has tried many ports of this router lately.',
    until: (time: string) => `until ${time}`, neverBlock: 'Never block',
    limits: 'It only refuses connections that start on the internet. Your own networks are never blocked, and your devices still reach every website. Most useful if you have port forwards, as everything else is closed anyway.',
    list: 'Addresses that other users of CrowdSec noticed', modes: {
      off: ['Do not use them', 'CrowdSec then talks to nobody on the internet.'],
      receive: ['Receive the short list', 'Up to 3,000 addresses. The router registers with CrowdSec, a French company, which then sees your internet address, the version and the rules in use.'],
      share: ['Receive the full list, and share', 'The router also tells CrowdSec who tried many ports here: the address, the kind of attempt and the time. CrowdSec gives the full list only to those who share regularly.'],
    } as Record<'off' | 'receive' | 'share', [string, string]>,
    allow: 'Never block these', allowHint: 'Addresses or networks, one per line. They are not reported either.', badAllow: (x: string) => `${x} is not an address or a network`,
  },
  netbird: {
    title: 'NetBird', states: { starting: 'Starting…', login: 'Not logged in', connecting: 'Connecting…', up: 'Connected', stopped: 'Stopped' },
    stopped: (why: string) => `The router stopped NetBird: ${why}. It stays off until you apply a change again.`,
    name: 'Name', address: 'Address', devices: 'Other peers connected',
    login: 'Log in', loginHint: 'Opens a page of NetBird, or of your own server, where you allow this router.', open: 'Open the login page', waiting: 'Preparing the link…', key: 'Or use a setup key', keyHint: 'It is used once and never stored.', useKey: 'Use the key',
    logout: 'Leave the NetBird network', logoutAsk: 'Leave the NetBird network? If you are connected through it, you lose the connection.',
    policies: 'NetBird\'s own access policies do not apply on this router. Only the settings on this page decide what NetBird peers can reach. Nothing is open to them at first.',
    server: 'What the NetBird server can still do', serverList: [
      'Collect traffic logs: when it turns them on, the router sends records of its NetBird connections to that server. This cannot be switched off on the router.',
      'Check whether files or programs that it names exist on the router. It learns only whether they exist.',
      'Disconnect the router from the NetBird network, or give it another address.',
    ],
    cannot: 'It cannot open the router, run commands, use NetBird SSH or remote desktop, update NetBird, or change the router\'s firewall, routes or DNS: the router turns all of that off and checks it at every start.',
    manage: 'Manage this router from NetBird', manageHint: 'Opens this page and SSH to the peers in your NetBird network. Nothing else is open to them.',
    networks: 'Networks that NetBird peers may reach', networksHint: 'In NetBird, also add a network route for them through this router. Devices in these networks cannot open connections to NetBird peers.',
    url: 'Your own server', urlHint: 'For example https://netbird.example.eu. Leave this empty to use NetBird\'s.', badUrl: 'This must look like https://netbird.example.eu', hostname: 'Name in NetBird', hostnameHint: 'Used when the router joins. Leave this empty to use the name of the router.',
    first: 'Apply the change first. Then you can log in here.', together: 'Tailscale and NetBird cannot run together for now: both use the same addresses.',
  },

  devices: { title: 'Devices', search: 'Search', name: 'Name', ip: 'Address', mac: 'Hardware address', network: 'Network', port: 'Port', seen: 'Last seen', unknown: 'Unknown', you: 'This device', empty: 'No devices found.', connected: 'Connected', quiet: 'Not active', via: 'Goes out through', all: 'All networks', status: 'Status' },

  history: {
    title: 'History', intro: 'Every change that was applied. You can go back to any configuration that is still stored.', empty: 'No changes yet.',
    result: { confirmed: 'Kept', reverted: 'Undone', failed: 'Could not be undone' }, number: 'Configuration', when: 'When', outcome: 'Result', running: 'Running now', back: 'Go back to this',
    differences: (n: number) => `If you go back to configuration ${n}, this changes:`, same: 'It is the same as the running configuration.', replaces: 'This replaces the changes that you have not applied yet.',
    reasons: { 'not confirmed in time': 'Nobody confirmed it in time', 'undone by the administrator': 'Undone by an administrator', 'the router restarted before confirmation': 'The router restarted before it was confirmed' } as Record<string, string>,
  },

  apply: {
    count: (n: number) => s(n, 'change', 'changes'), notApplied: 'not applied yet', review: 'Review and apply', discard: 'Discard', discardAsk: 'Discard all changes that are not applied yet?',
    title: 'Apply these changes?', checking: 'The router is checking the changes…', problems: 'The router does not accept this configuration:', safe: (n: string) => `The router undoes everything by itself unless you confirm within ${n}.`,
    risky: 'This affects the connection that you are using right now. You may lose it for a moment.', resets: 'All open connections end, for example downloads, calls and games. They can start again right away.',
    moves: (a: string) => `The router gets a new address: ${a}. This page cannot follow it.`,
    movesSteps: ['Copy the link below, then apply the change.', 'Your device needs a new address: unplug its cable for a moment, or reconnect to the Wi-Fi.', 'Open the link, accept the certificate warning, log in, and confirm.'],
    movesLink: 'Link to the new address', copy: 'Copy', copied: 'Copied', time: 'Time to confirm', minutes: (n: number) => (n % 60 ? `${n} seconds` : s(n / 60, 'minute', 'minutes')), go: 'Apply changes',
    sending: 'Applying…', sendingText: 'This takes a few seconds.', sendingLost: 'The connection was interrupted. Looking for the router…',
    waiting: 'Does everything still work?', waitingText: 'The change is active. Keep it, or the router undoes it.', left: 'seconds left', keep: 'Keep changes', undo: 'Undo now', keeping: 'Saving…', undoing: 'Undoing…',
    testing: 'Testing the connection to the router…', reachable: 'This page still reaches the router.', unreachable: 'This page cannot reach the router right now. Trying again…', unreachableHint: 'If the connection does not come back, you do not need to do anything: the router undoes the change by itself.',
    late: 'The time is up. The router is going back to the previous configuration…', stuck: 'Still no connection. Check that your device has a network address: unplug its cable for a moment, or reconnect to the Wi-Fi.',
    moved: 'The router has a new address. Confirm the change there:', movedLate: 'If you confirmed the change at the new address, continue there and close this page. If not, the router comes back to this address in a moment.',
    kept: 'Changes saved', keptText: 'The new configuration stays, also after a restart.', undone: 'Change undone', cut: 'Your change cut the connection, so the router undid it.', timeout: 'Nobody confirmed the change in time, so the router undid it.', asked: 'The previous configuration is active again.', because: (r: string) => `The router undid the change: ${r}`, stillThere: 'Your changes are still here, so you can correct them.',
    refused: 'Not applied', never: 'The change did not reach the router. Nothing was changed.', nothing: 'No change is waiting for confirmation. The history shows what happened to the last ones.', nothingTitle: 'Nothing to confirm',
  },

  fields: {
    port: 'port', only: 'only for', as: 'VLAN on your side', community: 'shared list', allow: 'never blocks', name: 'name', role: 'role', network: 'network', tagged: 'tagged networks', mtu: 'MTU', address: 'address', vlan: 'VLAN', dhcp: 'DHCP', lease: 'lease time', management: 'may manage the router', addressing: 'address', password: 'password', tier: 'priority', weight: 'share', check: 'test addresses', down: 'download speed', up: 'upload speed', endpoint: 'server', dns: 'DNS server', ipv6: 'IPv6', subnet: 'IPv6 subnet', address6: 'IPv6 address', via: 'connection', key: 'private key', server: 'key of the server', psk: 'shared key', members: 'members', allDown: 'if all are down', presets: 'premade lists', entries: 'own addresses', resolver: 'DNS', updates: 'look for updates daily', version: 'version', manage: 'manage the router', networks: 'reachable networks', control: 'server' },
  diff: {
    package: (n: string) => `Package ${n}`,
    none: 'none', sameKey: 'unchanged', newKey: 'new', router: 'Router',
    port: (n: string) => `Port ${n}`, network: (n: string) => `Network ${n}`, wan: (n: string) => `Internet connection ${n}`, through: (n: string) => `Provider service ${n}`, vpn: (n: string) => `VPN ${n}`, group: (n: string) => `Group ${n}`, list: (n: string) => `Address list ${n}`,
    gateway: (g: string) => `gateway ${g}`, pppoe: (u: string) => `PPPoE as ${u}`, added: (w: string, d: string) => (d ? `${w}: new, ${d}` : `${w}: new`), removed: (w: string) => `${w}: deleted`, changed: (w: string, f: string, a: string, b: string) => `${w}: ${f} ${a} → ${b}`, order: (w: string) => `${w}: new order of the rules`,
    rule: (who: string, what: string, via: string) => `${who}, ${what}, through ${via}`, firewall: (ok: boolean, a: string, b: string, w: string) => `${ok ? 'allow' : 'block'} ${a} to ${b}, ${w}`, forward: (w: string, p: string, to: string, from: string) => `${p} on ${w} to ${to}, for ${from}`,
    kinds: { add: 'New', remove: 'Deleted', change: 'Changed' },
  },
  uses: { network: (n: string) => `network ${n}`, vpn: (n: string) => `VPN ${n}`, group: (n: string) => `group ${n}`, rule: (n: number) => `routing rule ${n}`, firewall: (n: number) => `firewall rule ${n}`, forward: (n: number) => `port forward ${n}`, port: (n: string) => `port ${n}`, inUse: (u: string) => `In use by ${u}. Change those first.` },
  errors: {
    unreachable: 'The router does not answer.', unexpected: (n: number) => `The router answered with an error (${n}).`,
    gateway: 'Enter an address inside a network, such as 10.0.20.1/24.', overlap: (n: string) => `This overlaps with the network ${n}.`, name: 'Use lower case letters, digits and _, starting with a letter. At most 24 characters.', portName: 'Use lower case letters, digits, - and _, starting with a letter. At most 12 characters.', taken: 'This name is already used.', reserved: 'This name is reserved.',
    ip: 'Enter an IPv4 address.', prefix: 'Enter a range such as 192.0.2.0/24.', ports: 'Enter ports such as 443 or 8000-8100.', number: (a: number, b: number) => `Enter a number from ${a} to ${b}.`, range: 'The addresses must be inside the network, and must not include the router.', vlan: 'This VLAN is already used.',
  },
}

// What to set in each router for a WAN behind a Proxmox host. "n" has the values:
// address, gateway, mask, bits, six (null, or prefix, address, gateway, lan), extras, port.
// A step is a text, or { code } to paste. SPDX-License-Identifier: AGPL-3.0-or-later
const checksums = 'Turn off “hardware checksum offload”, or the router may drop or slow down traffic: Proxmox’s virtual network cards (VirtIO) do not work with it.'
const cards = 'The first network card of the virtual machine is the WAN, the second one the LAN.'

export const routers = {
  thermopylae: { name: 'thermopylae-os', tested: true, steps: (n) => [
    `Settings, Internet: a fixed address, ${n.address}, and the gateway ${n.gateway}.`,
    ...(n.six ? [`There, too, for IPv6 choose “Fixed”: the subnet ${n.six.prefix}, the gateway ${n.six.gateway} and the router’s address ${n.six.address}. This needs version 0.2.1 or later.`] : []),
    ...(n.extras.length ? ['Settings, Tools, “Addresses from your provider”: add the extra addresses. Then a port forward can use one, and devices can go out with one. This needs version 0.2.1 or later.'] : []),
  ] },
  opnsense: { name: 'OPNsense', steps: (n) => [
    `Interfaces, WAN: “Static IPv4”, ${n.address}. Add the gateway ${n.gateway}. Remove the tick at “Block private networks”: the address between host and router is a private one.`,
    `Interfaces, Settings. ${checksums}`,
    ...(n.six ? [`Interfaces, WAN: “Static IPv6”, ${n.six.address}, with the gateway ${n.six.gateway}. Interfaces, LAN: “Static IPv6”, ${n.six.lan}. Then turn on router advertisements for the LAN under Services.`] : []),
    ...(n.extras.length ? ['Interfaces, Virtual IPs, Settings: add each extra address as “IP Alias” on the WAN, with the length /32.'] : []),
    'Forward ports under Firewall, NAT, Destination NAT (before 26.1: Port Forward). The destination is the WAN address, or one of the virtual IPs. It also needs a firewall rule that lets it pass.',
  ] },
  pfsense: { name: 'pfSense', steps: (n) => [
    `Interfaces, WAN: “Static IPv4”, ${n.address}. Add the gateway ${n.gateway}. Remove the tick at “Block private networks and loopback addresses”: the address between host and router is a private one.`,
    `System, Advanced, Networking. ${checksums}`,
    ...(n.six ? [`Interfaces, WAN: “Static IPv6”, ${n.six.address}, with the gateway ${n.six.gateway}. Interfaces, LAN: “Static IPv6”, ${n.six.lan}. Then turn on router advertisements for the LAN under Services.`] : []),
    ...(n.extras.length ? ['Firewall, Virtual IPs: add each extra address as “IP Alias” on the WAN, with the length /32.'] : []),
    'Forward ports under Firewall, NAT, Port Forward. The destination is the WAN address, or one of the virtual IPs.',
  ] },
  openwrt: { name: 'OpenWrt', steps: (n) => [
    'Here, the first network card of the virtual machine is the LAN, and the second one the WAN (eth1). In its console:',
    { code: ['uci set network.wan=interface', 'uci set network.wan.device=eth1', 'uci set network.wan.proto=static', `uci set network.wan.ipaddr=${n.address.split('/')[0]}`, `uci set network.wan.netmask=${n.mask}`, `uci set network.wan.gateway=${n.gateway}`, 'uci -q delete network.wan.dns', 'uci add_list network.wan.dns=9.9.9.9',
      ...(n.six ? ['uci set network.wan6=interface', "uci set network.wan6.device='@wan'", 'uci set network.wan6.proto=static', `uci set network.wan6.ip6addr=${n.six.address}`, `uci set network.wan6.ip6gw=${n.six.gateway}`, `uci set network.wan6.ip6prefix=${n.six.prefix}`, 'uci set network.lan.ip6assign=64'] : []),
      'uci commit network', '/etc/init.d/network restart'].join('\n') },
    ...(n.extras.length ? ['The extra addresses need no address on the router. In a port forward, enter one as “External IP address”.'] : []),
    'Forward ports under Network, Firewall, Port Forwards.',
  ] },
  mikrotik: { name: 'MikroTik (CHR)', steps: (n) => [
    `${cards} A new CHR has no password and no firewall rules, and with this setup almost every port of your public address reaches it. Set both before you connect its WAN. Then:`,
    { code: ['/ip dhcp-client remove [find interface=ether1]', `/ip address add address=${n.address} interface=ether1`, `/ip route add gateway=${n.gateway}`, '/ip firewall nat add chain=srcnat out-interface=ether1 action=masquerade',
      ...(n.six ? [`/ipv6 address add address=${n.six.address} interface=ether1 advertise=no`, `/ipv6 route add dst-address=::/0 gateway=${n.six.gateway}`, `/ipv6 address add address=${n.six.lan} interface=ether2 advertise=yes`] : [])].join('\n') },
    ...(n.extras.length ? ['The extra addresses need no address on the router. In a dst-nat rule, enter one as “dst-address”.'] : []),
  ] },
  vyos: { name: 'VyOS', steps: (n) => [
    `${cards} In configuration mode:`,
    { code: [`set interfaces ethernet eth0 address ${n.address}`, `set protocols static route 0.0.0.0/0 next-hop ${n.gateway}`,
      ...(n.six ? [`set interfaces ethernet eth0 address ${n.six.address}`, `set protocols static route6 ::/0 next-hop ${n.six.gateway}`, `set interfaces ethernet eth1 address ${n.six.lan}`, `set service router-advert interface eth1 prefix ${n.six.net}`] : []), 'commit', 'save'].join('\n') },
    'VyOS has no address translation and no firewall rules when it is new. Add both before you use it.',
    ...(n.extras.length ? ['The extra addresses need no address on the router. In a destination NAT rule, enter one as the destination address.'] : []),
  ] },
  other: { name: 'Another router', steps: (n) => [
    `Its WAN gets the fixed address ${n.address} and the gateway ${n.gateway}. As a mask, /${n.bits} is ${n.mask}.`,
    'If it blocks private addresses on the WAN, switch that off: this address is one.',
    `If traffic is slow or gets lost: ${checksums[0].toLowerCase()}${checksums.slice(1)}`,
    ...(n.six ? [`For IPv6, the WAN gets ${n.six.address} and the gateway ${n.six.gateway}. The LAN gets ${n.six.lan}, and announces it to its devices.`] : []),
    ...(n.extras.length ? ['Extra addresses are often called virtual or additional addresses, or IP aliases. Add each to the WAN with the length /32.'] : []),
  ] },
}
/** What to look at if something does not work: a question, and what to do. */
export const checks = (n) => [
  ['The router does not reach the internet', [`In the router, ping ${n.gateway}. No answer: its network card is not on ${n.bridge}, or its address is wrong.`, 'It answers, but nothing further does: load the file on the host again. Without your confirmation, the old one came back after three minutes.', { code: 'ifreload -a' }]],
  ['A port cannot be reached from outside', ['Run this on the host, then try the port from outside, such as from a phone without Wi-Fi:', { code: `tcpdump -ni ${n.bridge} tcp port 443` }, 'Packets appear: the host does its part. Look at the port forward and the firewall in the router. Nothing appears: the port stays with the host, or your provider has a firewall before the server. Hetzner has one in Robot.']],
  ...(n.extras.length ? [['An extra address does not work', ['Run this on the host, then ping the address from outside:', { code: `tcpdump -ni ${n.uplink} host ${n.extras[0].split('/')[0]}` }, 'Nothing appears: your provider does not send it to this server yet, or wants a separate MAC address for it.']]] : []),
  ['Ping works, but websites hang or are slow', [checksums]],
]

// Drafts to start from, as the provider publishes them. Nobody has tried them
// with this router on a real line yet. Vodafone Greece, read on 2026-12-29:
// home https://assets.ctfassets.net/b79acpktwvj7/6TagyAA4h803w6pWHH2oQK/095e1ba4c86e5a8a804ef8c46ab89cfb/vasikes-rithmiseis-eksoplismou.pdf
// One Net https://assets.ctfassets.net/b79acpktwvj7/6Hy0R00kTHKKmohvDqpqXk/dad6602637ec9e3a170ae3d19322f853/vasikes-rythmiseis-exoplismou.pdf
// SPDX-License-Identifier: AGPL-3.0-or-later
export interface Draft {
  label: string
  kind: 'internet' | 'voice' | 'tv' | 'box'
  vlan: number
  pbit: number
  name: string
  addressing?: 'dhcp' | 'pppoe'
  domains?: string
  /** The provider's networks, where DHCP does not send them. */
  only?: string
}
export const drafts: Draft[] = [
  { label: 'Vodafone Greece, VLAN 835', kind: 'internet', vlan: 835, pbit: 0, name: 'internet', addressing: 'pppoe' },
  { label: 'Vodafone Greece, home, VLAN 837', kind: 'voice', vlan: 837, pbit: 5, name: 'voice', addressing: 'dhcp', domains: 'ngn.hol.net' },
  { label: 'Vodafone Greece, One Net, VLAN 838', kind: 'voice', vlan: 838, pbit: 5, name: 'voice', addressing: 'pppoe', domains: 'ims.vodafone.gr', only: '62.38.86.32/28, 62.38.86.48/28, 62.38.86.144/28, 62.38.87.112/28' },
  { label: 'Vodafone Greece, TV, VLAN 836', kind: 'box', vlan: 836, pbit: 4, name: 'tv' },
  { label: 'Vodafone Greece, TV, VLAN 836', kind: 'tv', vlan: 836, pbit: 4, name: 'tv', addressing: 'dhcp' },
  { label: 'Vodafone Greece, home, telephone, VLAN 837', kind: 'box', vlan: 837, pbit: 5, name: 'voice' },
  { label: 'Vodafone Greece, One Net, telephone, VLAN 838', kind: 'box', vlan: 838, pbit: 5, name: 'voice' },
]
/** Asked for, but nobody has told us numbers we could rely on. */
export const unknown = ['Nova Greece']

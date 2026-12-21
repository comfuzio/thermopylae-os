// Drafts to start from, collected from users' reports. No provider confirmed
// them, and nobody has tried them with this router on a real line yet.
// SPDX-License-Identifier: AGPL-3.0-or-later
export interface Draft {
  label: string
  kind: 'internet' | 'voice' | 'tv' | 'box'
  vlan: number
  pbit: number
  name: string
  addressing?: 'dhcp' | 'pppoe'
  domains?: string
}
export const drafts: Draft[] = [
  { label: 'Vodafone Greece, VLAN 835', kind: 'internet', vlan: 835, pbit: 0, name: 'internet', addressing: 'pppoe' },
  { label: 'Vodafone Greece, VLAN 837', kind: 'voice', vlan: 837, pbit: 5, name: 'voice', addressing: 'dhcp', domains: 'ims.vodafone.gr' },
  { label: 'Vodafone Greece, VLAN 838', kind: 'voice', vlan: 838, pbit: 5, name: 'voice', addressing: 'dhcp', domains: 'ims.vodafone.gr' },
  { label: 'Vodafone Greece, TV, VLAN 836', kind: 'box', vlan: 836, pbit: 0, name: 'tv' },
  { label: 'Vodafone Greece, TV, VLAN 836', kind: 'tv', vlan: 836, pbit: 0, name: 'tv', addressing: 'dhcp' },
  { label: 'Vodafone Greece, telephone, VLAN 837', kind: 'box', vlan: 837, pbit: 5, name: 'voice' },
  { label: 'Vodafone Greece, telephone, VLAN 838', kind: 'box', vlan: 838, pbit: 5, name: 'voice' },
]
/** Asked for, but nobody has told us numbers we could rely on. */
export const unknown = ['Nova Greece']

// Keep one destination map for direct links, notifications and benefits.
export const destination: Record<string, number> = {
  home: 0,
  shop: 1,
  store: 1,
  orders: 2,
  coupons: 3,
  wallet: 4,
  invite: 5,
  devices: 6,
  support: 7,
  help: 7,
  documents: 8,
  releases: 9,
  downloads: 9,
  profile: 10,
  traffic: 11,
  gifts: 12,
  account: 13,
  tools: 14,
  preferences: 15,
  about: 16,
  rewards: 17,
  invitations: 18,
  commission: 19,
  withdrawals: 20,
  ledger: 21,
  giftHistory: 22,
}

export function memberParent(index: number) {
  switch (index) {
    case 7:
    case 9:
      return 0
    case 3:
      return 1
    case 15:
    case 16:
      return 14
    case 17:
    case 18:
    case 19:
    case 20:
      return 5
    case 21:
      return 4
    case 22:
      return 12
    default:
      return 10
  }
}

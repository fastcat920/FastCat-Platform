import { webText } from './web-language'
export function bandwidth(mbps?: number) {
  return mbps ? mbps + ' Mbps' : webText('不限速', 'Unlimited')
}

import { GuidePreview, groupGuides } from './guide-preview'
const brandLogo = new URL('../../../design/brand/drawable-nodpi/fastcat_logo.png', import.meta.url).href
import { useState } from 'react'
import { ArrowRight, ArrowUpRight, Check, ChevronDown, Download, Menu, X } from 'lucide-react'
import type { PublicPlan, Article } from './contracts'
import { Visitor } from './chat'
import { OfferPrice } from './commerce'
import { DownloadList, useDownloads, detect, platforms } from './downloads'
import { RichText } from './site'
import { Brand, bytes, Empty, Modal, useApp, useLoad } from './ui'
import './website.css'
import { usePublicBulletins } from './bulletins'

const navigation = [
  ['product', '产品'],
  ['plans', '套餐'],
  ['downloads', '客户端下载'],
  ['announcements', '公告'],
  ['guides', '帮助中心'],
]
const common = [
  [
    '网页登录会占用一个设备名额吗？',
    '不会。设备名额用于客户端。名额已满时，你仍可在会员中心的「设备与账户」中移除旧设备。',
  ],
  [
    '如何选择一条线路？',
    '安装客户端并登录账号，打开首页的「选择线路」。可使用自动选择、分组优选，也可以指定线路。',
  ],
  ['可以在哪里查看套餐使用量？', '打开客户端首页或登录会员中心，查看本期流量、重置日期和套餐到期日。'],
]
function Landscape() {
  // The connecting line is drawn through a single coordinate system at every viewport width.
  return (
    <svg className="atlas" viewBox="0 0 640 470" fill="none" aria-hidden="true">
      <defs>
        <linearGradient id="sky" x1="0" y1="0" x2=".4" y2="1">
          <stop stopColor="#c8dcff" />
          <stop offset=".69" stopColor="#f5f7ff" />
        </linearGradient>
        <linearGradient id="hill" x1=".2" y1=".25" x2=".5" y2="1">
          <stop stopColor="#416fe4" />
          <stop offset="1" stopColor="#112d8d" />
        </linearGradient>
        <clipPath id="round">
          <rect width="640" height="470" rx="32" />
        </clipPath>
        <pattern id="raster" patternUnits="userSpaceOnUse" width="24" height="24">
          <circle cx="12" cy="12" r="1" fill="#5880d2" opacity=".38" />
        </pattern>
      </defs>
      <g clipPath="url(#round)">
        <path fill="url(#sky)" d="M0 0h640v470H0z" />
        <path fill="url(#raster)" d="M0 0h640v260H0z" />
        <circle cx="426" cy="144" r="88" fill="#fff9e4" />
        <circle cx="426" cy="144" r="108" stroke="white" opacity=".6" />
        <path
          fill="#a5c2fb"
          d="M0 201 62 156 134 185 186 169 286 204 339 159 382 174 455 132 509 156 586 127 640 105V470H0Z"
        />
        <path fill="#81a5fa" d="M0 135 104 173 170 221 257 189 377 219 490 151 577 189 640 159V470H0Z" />
        <path fill="#5986ea" d="M0 290 78 249 149 199 293 260 365 237 470 250 579 172 640 137V470H0Z" />
        <path fill="url(#hill)" d="M0 203C124 245 204 316 322 274S521 190 640 255V470H0Z" />
        <g opacity=".29" stroke="#aac4ff">
          {Array.from({ length: 21 }, (_, i) => (
            <path
              key={i}
              d={`M-5 ${203 + i * 12}C124 ${245 + i * 14} 204 ${316 + i * 11} 322 ${274 + i * 9}S521 ${190 + i * 13} 645 ${255 + i * 10}`}
            />
          ))}
        </g>
        <path fill="#183eaa" d="M0 421Q78 349 189 374C342 413 489 219 640 309V470H0Z" />
        <path fill="#0f2879" d="M0 323C177 321 212 509 640 348V470H0Z" />
        <path
          d="M-5 394Q34 296 141 295C330 298 238 96 503 200Q599 245 648 72"
          stroke="#284cca"
          strokeWidth="7"
          opacity=".42"
        />
        <path
          d="M-5 394Q34 296 141 295C330 298 238 96 503 200Q599 245 648 72"
          stroke="#fff"
          strokeWidth="3.5"
        />
        {[
          [141, 295],
          [311, 191],
          [503, 200],
        ].map(([x, y]) => (
          <g key={x} transform={`translate(${x} ${y})`}>
            <circle r="26" fill="white" opacity=".23" />
            <circle r="13" fill="white" />
            <circle r="6" fill="#183eaa" />
          </g>
        ))}
        <g transform="translate(109 207)">
          <path d="m32 66-9-11h18z" fill="white" />
          <rect width="64" height="58" rx="15" fill="white" />
          <image x="12" y="8" width="40" height="40" href={brandLogo} />
        </g>
        <g stroke="#fff" strokeLinecap="round" strokeWidth="2" opacity=".72">
          <path d="M37 42h12m-6-6v12M592 416h12m-6-6v12" />
        </g>
      </g>
    </svg>
  )
}

function SharedGuide({ id }: { id: string }) {
  const valid = /^[1-9][0-9]{0,18}$/.test(id)
  const { data, message } = useLoad<Article>(valid ? '/v1/public/guides/' + id : null)
  return (
    <Modal
      title={data?.title || '使用指南'}
      close={() => {
        location.hash = '/site'
      }}
    >
      {data ? (
        <GuidePreview body={data.body} />
      ) : valid ? (
        message || <Empty>正在读取指南…</Empty>
      ) : (
        <Empty>文档地址无效</Empty>
      )}
    </Modal>
  )
}
export function Website({ signedIn, guide = '' }: { signedIn: boolean; guide?: string }) {
  const { features } = useApp()
  const shop = useLoad<PublicPlan[]>('/v1/public/store')
  const bulletins = usePublicBulletins(signedIn)
  const articles = useLoad<Article[]>('/v1/public/articles/web', 60000, true)
  const releases = useDownloads()
  const system = platforms.find((p) => p.id === detect())
  const packages =
    releases.data
      ?.filter(
        (r) => r.platform === system?.id || (system?.id === 'macos' && r.platform === 'macos-store'),
      )
      .flatMap((r) => r.artifacts) ?? []
  const direct =
    packages.length === 1 &&
    ['universal', 'appstore'].some((k) => packages[0].arch === k || packages[0].format === k)
      ? packages[0]
      : null
  const [menu, open] = useState(false)
  const prefix =
    features.entry?.member && features.entry.member !== location.origin
      ? features.entry.member + '/'
      : ''
  const member = prefix + (signedIn ? '#/member' : '#/login')
  const start = signedIn || !features.signup ? member : prefix + '#/register'
  const go = (id: string) => {
    open(false)
    const section = window.document.getElementById('website-' + id)
    section?.focus({ preventScroll: true })
    section?.scrollIntoView({ block: 'start' })
  }
  return (
    <div className="website">
      <header className="site-head">
        <button className="site-mark" onClick={() => go('product')} aria-label="FastCat 首页">
          <Brand />
        </button>
        <div
          id="site-menu"
          role="navigation"
          aria-label="官网导航"
          className={menu ? 'site-nav expanded' : 'site-nav'}
        >
          {navigation.map(([key, label]) => (
            <button key={key} onClick={() => go(key)}>
              {label}
            </button>
          ))}
        </div>
        <div className="site-tools">
          {signedIn ? <a href={prefix + '#/member?tab=help'}>在线客服</a> : <Visitor locked={false} />}
          <a className="site-login" href={member}>
            {signedIn ? '会员中心' : '登录'}
            <ArrowUpRight />
          </a>
          <button
            className="open-menu"
            aria-expanded={menu}
            aria-label={menu ? '收起导航' : '展开导航'}
            aria-controls="site-menu"
            onClick={() => open(!menu)}
          >
            {menu ? <X /> : <Menu />}
          </button>
        </div>
      </header>
      <div className="site-body" role="main">
        {bulletins.banner}
        <section className="site-hero" tabIndex={-1} id="website-product">
          <div>
            <h1>
              一个账号，
              <br />
              连接你的每台设备
            </h1>
            <p>手机、电脑和 Apple TV 共享套餐。选择一条线路，轻点即可连接。</p>
            <div className="site-cta">
              {direct ? (
                <a className="fastDownload" target="_blank" rel="noopener noreferrer" href={direct.url}>
                  <Download />
                  {direct.format === 'appstore' ? '前往 App Store' : '下载 ' + system?.label + ' 版'}
                </a>
              ) : (
                <button className="primary" onClick={() => go('downloads')}>
                  <Download />
                  {system ? '下载 ' + system.label + ' 版' : '选择下载平台'}
                </button>
              )}
              <button className="platformLink" onClick={() => go('downloads')}>
                其他平台
              </button>
              <a href={start}>
                {signedIn ? '进入会员中心' : features.signup ? '注册账号' : '登录账号'}
                <ArrowRight />
              </a>
            </div>
          </div>
          <div className="productScene">
            <Landscape />
            <div className="productSample" aria-label="客户端连接示例">
              <span>FastCat</span>
              <strong>
                <Check />
                已连接
              </strong>
              <span>新加坡 02　42 ms</span>
            </div>
          </div>
        </section>
        <section className="site-section" tabIndex={-1} id="website-plans">
          <h2>选择套餐</h2>
          <p>比较每月流量和设备上限，登录后查看你的优惠价。</p>
          {shop.message ??
            (shop.data?.length ? (
              <div className="product-grid">
                {shop.data.map((p) => (
                  <article key={p.plan}>
                    <div>
                      <h3>{p.name}</h3>
                      {p.offer.periods[0]?.campaign && (
                        <span className="pill red">{p.offer.periods[0].campaign}</span>
                      )}
                    </div>
                    <OfferPrice offer={p.offer} />
                    <ul>
                      <li>
                        <Check />
                        每月 {bytes(p.quota)}
                      </li>
                      <li>
                        <Check />
                        最多 {p.devices} 台设备
                      </li>
                    </ul>
                    {p.description && <div className="planDescription"><RichText body={p.description} /></div>}
                    <a href={member + '?tab=shop&plan=' + encodeURIComponent(p.plan)}>
                      {signedIn ? '前往商店' : '登录查看优惠'}
                      <ArrowRight />
                    </a>
                  </article>
                ))}
              </div>
            ) : (
              <Empty>暂无在售套餐</Empty>
            ))}
        </section>
        <section className="site-section" tabIndex={-1} id="website-downloads">
          <h2>下载与安装</h2>
          <p>选择设备平台，查看公开版本和安装步骤。</p>
          <DownloadList result={releases} />
        </section>
        {bulletins.archive}
        <section className="site-section site-help" tabIndex={-1} id="website-guides">
          <div>
            <h2>帮助中心</h2>
            <p>需要进一步帮助？</p>
            {signedIn ? (
              <a href={prefix + '#/member?tab=help'}>
                在线客服 <ArrowUpRight />
              </a>
            ) : (
              <Visitor locked={false} />
            )}
          </div>
          <div>
            {common.map(([title, text]) => (
              <details key={title}>
                <summary>
                  {title}
                  <ChevronDown />
                </summary>
                <p>{text}</p>
              </details>
            ))}
            {articles.message}
            {groupGuides(articles.data).map(([name, list]) => (
              <div key={name} className="publicGuideGroup">
                <h3>{name}</h3>
                {list.map((a) => (
                  <details key={a.id}>
                    <summary>
                      {a.title}
                      <ChevronDown />
                    </summary>
                    <GuidePreview body={a.body} />
                  </details>
                ))}
              </div>
            ))}
          </div>
        </section>
      </div>
      <footer className="site-footer">
        <Brand />
        <div>
          {(['privacy', 'terms'] as const).map((key) => {
            const url = features.client_features?.links?.[key]
            if (!url?.startsWith('https://') || !URL.canParse(url)) return null
            return (
              <a key={key} href={url} target="_blank" rel="noopener noreferrer">
                {key === 'privacy' ? '隐私政策' : '用户协议'}
              </a>
            )
          })}
          <button onClick={() => go('guides')}>帮助中心与在线客服</button>
        </div>
      </footer>
      {guide && <SharedGuide key={guide} id={guide} />}
    </div>
  )
}

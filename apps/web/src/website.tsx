import { webText, localized, otherSite, LanguagePicker } from './web-language'
import { GuidePreview } from './guide-preview'
import { GuideArticle, GuideDirectory, useGuides } from './guide-directory'
import { LegalLinks } from './member-preferences'
const brandLogo = new URL('../../../design/brand/drawable-nodpi/fastcat_logo.png', import.meta.url).href
import { useLayoutEffect, useState } from 'react'
import {
  ArrowRight,
  ArrowUpRight,
  ChevronDown,
  ChevronLeft,
  Download,
  Menu,
  X,
  Power,
  Globe,
  ChevronRight,
  Bell,
  Headset,
} from 'lucide-react'
import type { PublicPlan, Article } from './contracts'
import { Visitor } from './chat'
import { OfferPrice, PlanFeatures } from './commerce'
import { DownloadList, useDownloads, detect, platforms } from './downloads'
import { RichText } from './site'
import { Brand, Empty, useApp, useLoad } from './ui'
import './website.css'
import { usePublicBulletins } from './bulletins'

const navigation = [
  ['product', webText('首页', 'Home')],
  ['plans', webText('套餐', 'Plan')],
  ['downloads', webText('客户端下载', 'Downloads')],
  ['announcements', webText('公告', 'Announcement')],
  ['guides', webText('文档', 'Documentation')],
]
const common = [
  [
    webText('网页登录会占用一个设备名额吗？', 'Does signing in here use a device slot?'),
    webText(
      '不会。设备名额用于客户端。名额已满时，你仍可在会员中心的「我的 → 设备管理」中移除旧设备。',
      'No. Only apps use device slots. If you reach your limit, go to Account → Devices in the member area to remove an old device.',
    ),
  ],
  [
    webText('如何选择一条线路？', 'How do I choose a route?'),
    webText(
      '安装客户端并登录账号，在首页选择「智能分流」或「全局代理」，再点「节点选择」。可以自动选择、选择组或手动指定线路。',
      'Install the app and sign in. On Home, choose Smart routing or Global proxy, then open Server selection. You can use automatic selection, pick a group or select a route.',
    ),
  ],
  [
    webText('可以在哪里查看套餐使用量？', 'Where can I see my data usage?'),
    webText(
      '打开客户端首页或登录会员中心，查看剩余流量和到期日。进入「我的 → 流量明细」可查看近 30 天的用量。',
      'Check your remaining data and expiry date on Home or in the member area. Go to Account → Data usage history to see the last 30 days.',
    ),
  ],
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
          <stop stopColor="#547bc5" />
          <stop offset="1" stopColor="#233e7a" />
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
        <path fill="#2c4f94" d="M0 421Q78 349 189 374C342 413 489 219 640 309V470H0Z" />
        <path fill="#182f61" d="M0 323C177 321 212 509 640 348V470H0Z" />
        <path
          d="M-5 394Q34 296 141 295C330 298 238 96 503 200Q599 245 648 72"
          stroke="#4566ae"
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
            <circle r="6" fill="#2c4f94" />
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
    <section className="card memberPage articlePage" aria-label={webText('使用文档', 'User guide')}>
      <h2>{localized(data?.title, data?.title_en) || webText('使用指南', 'Guides')}</h2>
      {data ? (
        <GuidePreview body={localized(data.body, data.body_en)} />
      ) : valid ? (
        message || <Empty>{webText('正在读取指南…', 'Loading guide…')}</Empty>
      ) : (
        <Empty>{webText('文档地址无效', 'Invalid guide link')}</Empty>
      )}
    </section>
  )
}
export function Website({ signedIn, guide = '' }: { signedIn: boolean; guide?: string }) {
  const { features } = useApp()
  const shop = useLoad<PublicPlan[]>('/v1/public/store')
  const bulletins = usePublicBulletins(signedIn)
  const articles = useGuides()
  const releases = useDownloads()
  const system = platforms.find((p) => p.id === detect())
  const packages = releases.forPlatform(system?.id || '').flatMap((r) => r.artifacts)
  const direct =
    packages.length === 1 &&
    ['universal', 'appstore'].some((k) => packages[0].arch === k || packages[0].format === k)
      ? packages[0]
      : null
  const [menu, open] = useState(false)
  const [reading, chooseGuide] = useState<string>(() => history.state?.publicGuide ?? '')
  const detail = guide ? (
    <SharedGuide key={guide} id={guide} />
  ) : reading ? (
    <GuideArticle key={reading} id={reading} source={articles} />
  ) : (
    bulletins.detail
  )
  const title = guide || reading ? webText('使用文档', 'User guide') : webText('公告详情', 'Announcement')
  function readGuide(id: string) {
    history.pushState({ publicGuide: id }, '')
    chooseGuide(id)
  }
  function back() {
    if (history.state?.publicGuide || history.state?.publicAnnouncement) history.back()
    else location.replace('#/site')
  }
  useLayoutEffect(() => {
    const onPop = () => chooseGuide(history.state?.publicGuide ?? '')
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const inDetail = !!detail
  useLayoutEffect(() => {
    if (!inDetail) return
    window.scrollTo(0, 0)
    document.querySelector<HTMLElement>('.siteReader h1')?.focus({ preventScroll: true })
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented && !document.querySelector('dialog[open]'))
        back()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [inDetail])
  const prefix =
    features.entry?.member && features.entry.member !== location.origin
      ? otherSite(features.entry.member)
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
      {detail && (
        <main className="siteReader">
          <header className="title">
            <button
              type="button"
              className="icon"
              onClick={back}
              aria-label={webText('返回官网', 'Back to website')}
            >
              <ChevronLeft />
            </button>
            <h1 tabIndex={-1}>{title}</h1>
          </header>
          {detail}
        </main>
      )}
      <div className="memberSurface" hidden={inDetail}>
        <header className="site-head">
          <button
            className="site-mark"
            onClick={() => go('product')}
            aria-label={webText('快猫首页', 'FastCat home')}
          >
            <Brand />
          </button>
          <div
            id="site-menu"
            role="navigation"
            aria-label={webText('官网导航', 'Site navigation')}
            className={menu ? 'site-nav expanded' : 'site-nav'}
          >
            {navigation.map(([key, label]) => (
              <button key={key} onClick={() => go(key)}>
                {label}
              </button>
            ))}
          </div>
          <div className="site-tools">
            <LanguagePicker compact />
            {signedIn ? (
              <a href={prefix + '#/member?tab=help'}>{webText('在线客服', 'Support')}</a>
            ) : (
              <Visitor locked={false} />
            )}
            <a className="site-login" href={member}>
              {signedIn ? webText('会员中心', 'Member center') : webText('登录', 'Sign in')}
              <ArrowUpRight />
            </a>
            <button
              className="open-menu"
              aria-expanded={menu}
              aria-label={menu ? webText('收起导航', 'Close menu') : webText('展开导航', 'Open menu')}
              aria-controls="site-menu"
              onClick={() => open(!menu)}
            >
              {menu ? <X /> : <Menu />}
            </button>
          </div>
        </header>
        <div className="site-body" role="main">
          {!inDetail && bulletins.banner}
          <section className="site-hero" tabIndex={-1} id="website-product">
            <div>
              <h1>
                {webText('一个账号，', 'One account.')} <br />
                {webText('连接你的每台设备', 'All your devices.')}
              </h1>
              <p>
                {webText(
                  '手机、电脑和 Apple TV 共享套餐。在首页选择模式和节点，轻点即可连接。',
                  'Share one plan across your phone, computer and Apple TV. Choose a mode and a server, then tap to connect.',
                )}
              </p>
              <div className="site-cta">
                {direct ? (
                  <a
                    className="fastDownload"
                    target="_blank"
                    rel="noopener noreferrer"
                    href={direct.url}
                  >
                    <Download />
                    {direct.format === 'appstore'
                      ? system?.label + webText(' · 前往 App Store', ' · App Store')
                      : webText('下载 ', 'Download for ') + system?.label + webText(' 版', '')}
                  </a>
                ) : (
                  <button
                    className="primary"
                    onClick={() => {
                      if (system) releases.choose(system.id)
                      go('downloads')
                    }}
                  >
                    {packages.length ? <Download /> : <ArrowRight />}
                    {!system
                      ? webText('选择下载平台', 'Choose a platform')
                      : packages.length
                        ? webText('选择 ', 'Choose a ') + system.label + webText(' 安装包', ' installer')
                        : webText('查看 ', 'View ') +
                          system.label +
                          webText(' 安装说明', ' installation steps')}
                  </button>
                )}
                {system && (
                  <button className="platformLink" onClick={() => go('downloads')}>
                    {webText('其他平台', 'Other platforms')}
                  </button>
                )}
                <a href={start}>
                  {signedIn
                    ? webText('进入会员中心', 'Member area')
                    : features.signup
                      ? webText('注册账号', 'Create account')
                      : webText('登录账号', 'Sign in')}
                  <ArrowRight />
                </a>
              </div>
            </div>
            <div className="productScene">
              <Landscape />
              <div
                className="productSample"
                role="img"
                aria-label={webText(
                  '客户端首页示例，已连接，智能分流，自动选择节点',
                  'Connected app using smart routing and automatic server selection',
                )}
              >
                <header>
                  <Brand />
                  <span>
                    <Bell />
                    <Headset />
                  </span>
                </header>
                <div className="samplePower">
                  <Power />
                  <small>00:12:39</small>
                </div>
                <strong>{webText('已连接', 'Connected')}</strong>
                <div className="sampleModes">
                  <b>{webText('智能分流', 'Smart routing')}</b>
                  <span>{webText('全局代理', 'Global proxy')}</span>
                </div>
                <div className="sampleRoute">
                  <Globe />
                  <span>{webText('节点选择', 'Server selection')}</span>
                  <b>{webText('自动选择', 'Automatic')}</b>
                  <ChevronRight />
                </div>
              </div>
            </div>
          </section>
          <section className="site-section" tabIndex={-1} id="website-plans">
            <h2>{webText('选择套餐', 'Choose a plan')}</h2>
            <p>
              {webText(
                '比较每月流量和设备上限，登录后查看你的优惠价。',
                'Compare monthly data and device limits. Sign in to see your price.',
              )}
            </p>
            {shop.message ??
              (shop.data?.length ? (
                <div className="product-grid">
                  {shop.data.map((p) => (
                    <article key={p.plan}>
                      <div>
                        <h3>{localized(p.name, p.name_en)}</h3>
                        {p.offer.periods[0]?.campaign && (
                          <span className="pill red">{p.offer.periods[0].campaign}</span>
                        )}
                      </div>
                      <OfferPrice offer={p.offer} />
                      <PlanFeatures plan={p} />
                      {localized(p.description, p.description_en) && (
                        <div className="planDescription">
                          <RichText body={localized(p.description, p.description_en)} />
                        </div>
                      )}
                      <a href={member + '?tab=shop&plan=' + encodeURIComponent(p.plan)}>
                        {signedIn
                          ? webText('前往商店', 'Go to store')
                          : webText('登录查看优惠', 'Sign in for offers')}
                        <ArrowRight />
                      </a>
                    </article>
                  ))}
                </div>
              ) : (
                <Empty>{webText('暂无在售套餐', 'No plans are on sale')}</Empty>
              ))}
          </section>
          <section className="site-section" tabIndex={-1} id="website-downloads">
            <h2>{webText('下载与安装', 'Download and install')}</h2>
            <p>
              {webText(
                '选择设备平台，查看可用版本和安装步骤。',
                'Choose your platform to see available versions and installation steps.',
              )}
            </p>
            <DownloadList result={releases} />
          </section>
          {bulletins.archive}
          <section className="site-section site-help" tabIndex={-1} id="website-guides">
            <div>
              <h2>{webText('文档与帮助', 'Guides and support')}</h2>
              <p>{webText('需要进一步帮助？', 'Need more help?')}</p>
              {signedIn ? (
                <a href={prefix + '#/member?tab=help'}>
                  {webText('在线客服', 'Support')} <ArrowUpRight />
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
              {articles.data?.some((x) => x.kind === 'guide') && (
                <GuideDirectory items={articles.data} readGuide={readGuide} />
              )}
            </div>
          </section>
        </div>
        <footer className="site-footer">
          <Brand />
          <div>
            <LegalLinks features={features} />
            <button onClick={() => go('guides')}>
              {webText('帮助中心与在线客服', 'Help and live support')}
            </button>
          </div>
        </footer>
      </div>
    </div>
  )
}

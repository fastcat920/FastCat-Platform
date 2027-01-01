import { localized, webText } from './web-language'
import { ServiceIcon, serviceDate } from './service-page'
import type { Article } from './contracts'
import { GuidePreview, groupGuides } from './guide-preview'
import { Empty, useLoad } from './ui'

// The directory and its detail use one refresh cycle. Opening a row must not
// refetch the entire library or discard scroll position while reading.
export function useGuides(active = true) {
  return useLoad<Article[]>(active ? '/v1/public/articles/web' : null, 60000, true)
}

// Directory ids are opaque. Only explicitly shared links use /public/guides/{number}.
export function GuideArticle({ id, source }: { id: string; source: ReturnType<typeof useGuides> }) {
  const { data, message } = source
  const article = data?.find((x) => x.kind === 'guide' && x.id === id)
  return (
    <section className="fcService memberPage articlePage" aria-label={webText('文档详情', 'Guide')}>
      {message}
      {article ? (
        <>
          <h2>{localized(article.title, article.title_en)}</h2>
          {article.updated > 0 && (
            <small>
              {webText('更新时间：', 'Updated: ')}
              {serviceDate(article.updated)}
            </small>
          )}
          <GuidePreview body={localized(article.body, article.body_en)} />
        </>
      ) : (
        !message && <Empty>{webText('文档已下架或不可见', 'This guide is no longer available')}</Empty>
      )}
    </section>
  )
}

export function GuideDirectory({
  items,
  readGuide,
}: {
  items: Article[]
  readGuide: (id: string) => void
}) {
  const groups = groupGuides(items)
  return (
    <div className="fcService guideDirectory">
      {!groups.length && (
        <div className="fcEmpty">
          <ServiceIcon name="menu_book_outlined" size={48} />
          {webText('暂无文档', 'No documents')}
        </div>
      )}
      {groups.map(([name, docs]) => (
        <section key={name} className="fcGroup">
          <h3>{name === '未分类' && !docs[0]?.category ? webText('未分类', 'Uncategorized') : name}</h3>
          <div className="fcCard guideEntries">
            {docs.map((doc) => (
              <button className="guideLink" key={doc.id} type="button" onClick={() => readGuide(doc.id)}>
                <ServiceIcon name="article_outlined" />
                <span>
                  <strong>{localized(doc.title, doc.title_en)}</strong>
                  {doc.updated > 0 && (
                    <small>
                      {webText('更新：', 'Updated: ')}
                      {serviceDate(doc.updated)}
                    </small>
                  )}
                </span>
                <ServiceIcon name="chevron_right" />
              </button>
            ))}
          </div>
        </section>
      ))}
    </div>
  )
}

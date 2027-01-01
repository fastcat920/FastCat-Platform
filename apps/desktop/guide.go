package main

import (
	"os"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/plantext"
)

// For interactive guides the optional full version uses the system browser.
// The sandboxed local file contains only this
// guide, never the account session or a token-bearing URL.
func (a *app) openGuide(doc api.Article) error {
	if a.guideDir == "" {
		dir, err := os.MkdirTemp("", "fastcat-guides-*")
		if err != nil {
			return err
		}
		a.guideDir = dir
	}
	f, err := os.CreateTemp(a.guideDir, "guide-*.html")
	if err != nil {
		return err
	}
	path := f.Name()
	en := useEnglish.Load()
	title, body := doc.ReaderText(en)
	_, err = f.WriteString(plantext.GuidePageWithUpdate(title, body, true, doc.Updated, en))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = openLink(path)
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	time.AfterFunc(5*time.Minute, func() { _ = os.Remove(path) })
	return nil
}
func (a *app) guideDirectory() (page, error) {
	p := a.servicePage(tr("使用文档"), "profile")
	p.recordRefresh("content")
	var docs []api.Article
	if err := a.call("content", nil, &docs); err != nil {
		return p, err
	}
	a.documents = docs
	p.guideRows(docs)
	return p, nil
}

// Follow the published category order and the original order inside a group.
func (p *page) guideRows(docs []api.Article) {
	var categories []string
	groups := map[string][]api.Article{}
	for _, doc := range docs {
		if doc.Kind != "guide" {
			continue
		}
		category := strings.TrimSpace(doc.Category)
		if category == "" {
			category = tr("未分类")
		}
		if _, ok := groups[category]; !ok {
			categories = append(categories, category)
		}
		groups[category] = append(groups[category], doc)
	}
	if len(categories) == 0 {
		p.emptyRecords("menu_book_outlined", serviceText("暂无文档"))
		return
	}
	for _, name := range categories {
		p.recordSection(name)
		start := len(p.rows)
		for _, doc := range groups[name] {
			title, _ := doc.ReaderText(useEnglish.Load())
			info := recordColumn(4, recordText(title, 16, 400, "")).flex()
			if doc.Updated > 0 {
				info.children = append(info.children, recordText(strings.ReplaceAll(tr("更新：{0}"), "{0}", serviceTime(doc.Updated)), 13, 400, "muted"))
			}
			p.record("guide:"+doc.ID, recordRow(16, recordIcon("article_outlined", 24, "accent"), info, recordIcon("chevron_right", 24, "chevron")).atLeast(0, 62))
		}
		p.recordGroup(start, 16, 4)
	}
}

func (a *app) guidePage(doc api.Article) page {
	p := a.servicePage(tr("使用文档"), "content")
	title, source := doc.ReaderText(useEnglish.Load())
	p.record("", recordText(title, 18, 500, ""))
	if doc.Updated > 0 {
		p.record("", recordText(strings.ReplaceAll(tr("更新时间：{0}"), "{0}", serviceTime(doc.Updated)), 13, 400, "muted"))
	}
	runs := plantext.GuideRuns(source)
	var text strings.Builder
	for _, r := range runs {
		text.WriteString(r.Text)
	}
	if text.Len() > 0 {
		p.rows = append(p.rows, item{kind: "planText", detail: "article", text: text.String(), runs: runs})
	}
	// Native RichEdit and Pango render style runs and links. The optional
	// sandboxed page also displays media, tables and the interactive zoom view.
	if strings.Contains(source, "<") || text.Len() == 0 {
		p.support = shortcut("guideBrowser:"+doc.ID, tr("在浏览器中打开"))
	}
	return p
}
